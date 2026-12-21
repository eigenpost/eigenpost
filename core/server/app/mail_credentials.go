package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/identity"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/eigenpost/eigenpost/core/server/sieve"
	"github.com/eigenpost/eigenpost/core/server/smtp"
)

// MailCredentials opens what an account signs in to its mail servers with:
// the stored passwords through the keyring, or, for a provider account,
// access tokens from its grant. tokens is nil when no provider is
// configured.
type MailCredentials struct {
	Keyring *secrets.Keyring
	Tokens  *provider.Tokens
	// identity gives the access tokens of mailboxes on the bundled server,
	// whose IMAP host is BundledIMAPHost; nil when they keep their password.
	Identity        *identity.Tokens
	BundledIMAPHost string
}

// SignsInWithTokens reports whether account signs in with tokens from the
// bundled server's identity service: an eigenpost account, or a password
// account on the bundled server once the service is set up, whose stored
// password the first token request trades and deletes.
func (c MailCredentials) SignsInWithTokens(account auth.MailAccount) bool {
	if account.SignsInWithTokens() {
		return true
	}
	return c.Identity != nil && !account.IsProvider() && c.BundledIMAPHost != "" && SameMailHost(account.IMAPHost, c.BundledIMAPHost)
}

// IdentityToken is account's access token source at the identity service,
// with a refused sign-in as reauth, which marks the account as needing to
// sign in again as a refused password does.
func (c MailCredentials) IdentityToken(account auth.MailAccount, reauth func(error) error) func(ctx context.Context) (string, error) {
	if c.Identity == nil {
		return func(context.Context) (string, error) { return "", reauth(errIdentityOff) }
	}
	source := c.Identity.Source(account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, identity.ErrInvalidGrant) {
			return "", reauth(err)
		}
		return token, err
	}
}

func IMAPReauth(err error) error { return &imap.ErrReauthRequired{Err: err} }

func SMTPReauth(err error) error { return &smtp.ErrReauthRequired{Err: err} }

func SieveReauth(err error) error { return &sieve.ErrReauthRequired{Err: err} }

// IMAPToken is account's access token source for IMAP: a grant the
// provider refused is a refused sign-in, so the account is marked as
// needing to sign in again as for a refused password.
func (c MailCredentials) IMAPToken(account auth.MailAccount) (func(ctx context.Context) (string, error), error) {
	if c.Tokens == nil {
		return nil, fmt.Errorf("account %q signs in through %s, which is not configured", account.ID, account.SignInKind)
	}
	source := c.Tokens.Source(account.SignInKind, account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) {
			return "", &imap.ErrReauthRequired{Err: err}
		}
		return token, err
	}, nil
}

// SMTPToken is IMAPToken for SMTP.
func (c MailCredentials) SMTPToken(account auth.MailAccount) (func(ctx context.Context) (string, error), error) {
	if c.Tokens == nil {
		return nil, fmt.Errorf("account %q signs in through %s, which is not configured", account.ID, account.SignInKind)
	}
	source := c.Tokens.Source(account.SignInKind, account.OwnerUserID, account.ID)
	return func(ctx context.Context) (string, error) {
		token, err := source(ctx)
		if errors.Is(err, provider.ErrInvalidGrant) {
			return "", &smtp.ErrReauthRequired{Err: err}
		}
		return token, err
	}, nil
}

// errIdentityOff answers an account that signs in with tokens while the
// identity service isn't set up: it holds no password, so it must sign in
// again, which stores one.
var errIdentityOff = errors.New("the account signs in with tokens, but the bundled server's identity service isn't set up")
