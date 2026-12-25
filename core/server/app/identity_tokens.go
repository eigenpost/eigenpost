package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/identity"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IdentityClientSecretEnv names Eigenpost's client secret at the bundled
// server's identity service.
const IdentityClientSecretEnv = "EIGENPOST_IDENTITY_CLIENT_SECRET"

// IdentityStore is where the identity service's tokens are kept: in the
// account rows, sealed like the passwords. UseDatabase sets its store once the
// database is up, before the server starts; nothing asks for a token before.
type IdentityStore struct {
	Store   identityRows
	Locks   *pgxpool.Pool
	Keyring *secrets.Keyring
}

// identityRows is what IdentityStore needs of the auth store.
type identityRows interface {
	GetMailAccount(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error)
	SwitchMailAccountToIdentity(ctx context.Context, ownerUserID, accountID string, refresh []byte, sessionID string, ifPassword []byte) error
	RotateIdentityRefresh(ctx context.Context, ownerUserID, accountID, sessionID string, refresh []byte) error
}

// IdentityTokens is the bundled server's identity service with the access
// tokens kept for the accounts on it, and the store it keeps them in; nil
// for both when the operator file names no identity service or the secret
// isn't set, and mailboxes on the bundled server keep their password.
func (b *Bundled) IdentityTokens(logger *slog.Logger, keyring *secrets.Keyring) (*identity.Tokens, *IdentityStore, error) {
	if b == nil || b.Config.Identity == nil {
		if os.Getenv(IdentityClientSecretEnv) != "" {
			logger.Warn("the identity client secret is set, but the operator file's bundled block names no identity service; mailboxes keep their passwords", "env", IdentityClientSecretEnv)
		}
		return nil, nil, nil
	}
	secret := os.Getenv(IdentityClientSecretEnv)
	if secret == "" {
		logger.Warn("the bundled server's identity service is named, but its client secret isn't set; mailboxes keep their passwords", "env", IdentityClientSecretEnv)
		return nil, nil, nil
	}
	var opts []identity.Option
	if b.authKey != nil {
		opts = append(opts, identity.WithAuthKey(b.authKey.another))
	}
	client, err := identity.NewClient(b.Config.Identity.URL, b.Config.Identity.ClientID, secret, opts...)
	if err != nil {
		return nil, nil, fmt.Errorf("bundled server identity service: %w", err)
	}
	b.identity = client
	store := &IdentityStore{Keyring: keyring}
	tokens := identity.NewTokens(client, store, identity.WithLogger(logger), identity.WithVisitor(visitor), identity.WithLock(store.lock))
	logger.Info("mailboxes on the bundled server sign in with tokens", "identity", b.Config.Identity.URL, "clientId", b.Config.Identity.ClientID)
	return tokens, store, nil
}

// visitor is who a request comes from, for a stored password traded during
// it; none outside a request.
func visitor(ctx context.Context) (netip.Addr, string) {
	c := auth.SignInClientFrom(ctx)
	return c.Address, c.UserAgent
}

// maxRenewals bounds the renewals one process has under way, each holding a connection of locks.
const maxRenewals = 8

// UseDatabase keeps the sessions in store, and the locks of their renewals on db through
// connections of their own: a renewal holding one of db's while its read waits for another could
// leave every renewal waiting.
func (s *IdentityStore) UseDatabase(store identityRows, db *pgxpool.Pool) error {
	cfg := db.Config()
	cfg.MaxConns, cfg.MinConns, cfg.MinIdleConns, cfg.MaxConnIdleTime = maxRenewals, 0, 0, time.Minute
	locks, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		return fmt.Errorf("identity service: %w", err)
	}
	s.Store, s.Locks = store, locks
	return nil
}

// lock holds the account's renewal until unlock, against every process on the database. Postgres
// lets go of it by itself when the connection is lost.
func (s *IdentityStore) lock(ctx context.Context, accountID string) (unlock func(), err error) {
	if s.Locks == nil {
		return nil, errors.New("no database")
	}
	tx, err := s.Locks.Begin(ctx)
	if err != nil {
		return nil, err
	}
	// Nothing was written: rolling back only lets go, and on an error the connection is dropped.
	unlock = func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('identity renewal ' || $1, 0))`, accountID); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// Load returns the account's session, or the password it still keeps, to be
// traded once.
func (s *IdentityStore) Load(ctx context.Context, userID, accountID string) (identity.Held, error) {
	if s.Store == nil {
		return identity.Held{}, errors.New("no database")
	}
	account, err := s.Store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return identity.Held{}, err
	}
	switch {
	case account.SignsInWithTokens():
		refresh, err := s.Keyring.Open(account.IdentityRefreshEncrypted, auth.IdentityRefreshColumn.AD(account.ID))
		if err != nil {
			return identity.Held{}, fmt.Errorf("account %q: opening the refresh token: %w", accountID, err)
		}
		return identity.Held{RefreshToken: string(refresh), SessionID: account.IdentitySessionID}, nil
	case !account.IsProvider() && len(account.IMAPSecretEncrypted) > 0:
		password, err := s.Keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
		if err != nil {
			return identity.Held{}, fmt.Errorf("account %q: opening the stored password: %w", accountID, err)
		}
		return identity.Held{Username: account.IMAPUsername, Password: string(password)}, nil
	default:
		return identity.Held{}, fmt.Errorf("account %q has no session or password", accountID)
	}
}

// Save keeps g: the session's new refresh token, or after a trade the new
// session in place of the stored password, which is deleted, provided it is
// still the one traded.
func (s *IdentityStore) Save(ctx context.Context, userID, accountID string, from identity.Held, g identity.Grant) error {
	if s.Store == nil {
		return errors.New("no database")
	}
	sealed, err := s.Keyring.Seal([]byte(g.RefreshToken), auth.IdentityRefreshColumn.AD(accountID))
	if err != nil {
		return fmt.Errorf("account %q: sealing the refresh token: %w", accountID, err)
	}
	if from.Password == "" {
		err = s.Store.RotateIdentityRefresh(ctx, userID, accountID, from.SessionID, sealed)
	} else {
		var account auth.MailAccount
		account, err = s.Store.GetMailAccount(ctx, userID, accountID)
		if err == nil {
			// The same sealed bytes, so a password stored meanwhile keeps
			// its row: the trade was for the old one.
			err = s.Store.SwitchMailAccountToIdentity(ctx, userID, accountID, sealed, g.SessionID, s.stillHeld(account, from.Password))
		}
	}
	if errors.Is(err, auth.ErrMailAccountNotFound) {
		return fmt.Errorf("account %q: %w: %w", accountID, identity.ErrStale, err)
	}
	return err
}

// stillHeld is the account's sealed IMAP password when it is still password,
// else a value no row holds: one that doesn't open isn't the one traded.
func (s *IdentityStore) stillHeld(account auth.MailAccount, password string) []byte {
	if account.SignsInWithTokens() || account.IsProvider() || len(account.IMAPSecretEncrypted) == 0 {
		return []byte{0}
	}
	stored, err := s.Keyring.Open(account.IMAPSecretEncrypted, auth.IMAPSecretColumn.AD(account.ID))
	if err != nil || string(stored) != password {
		return []byte{0}
	}
	return account.IMAPSecretEncrypted
}
