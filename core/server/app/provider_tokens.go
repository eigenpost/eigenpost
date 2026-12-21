package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/secrets"
)

// BuildProviders builds the providers the operator configured, by name;
// empty when there are none.
func BuildProviders(cfg *config.Config) (map[string]*provider.Provider, error) {
	providers := map[string]*provider.Provider{}
	for _, name := range cfg.Providers() {
		registration, ok := cfg.Provider(name)
		if !ok {
			return nil, fmt.Errorf("provider %s is listed but not configured", name)
		}
		p, err := provider.New(registration)
		if err != nil {
			return nil, err
		}
		providers[name] = p
	}
	return providers, nil
}

// ProviderTokens is the access token cache over the live providers. It
// exists even with none set up, since an administrator can set one up at
// any time.
func ProviderTokens(logger *slog.Logger, providers *provider.Set, store auth.Store, keyring *secrets.Keyring) *provider.Tokens {
	return provider.NewTokens(providers, SealedGrants{Store: store, Keyring: keyring}, logger)
}

// SealedGrants keeps provider grants in the account rows, sealed with the
// keyring like the passwords and bound to their row and column.
type SealedGrants struct {
	Store interface {
		GetMailAccount(ctx context.Context, ownerUserID, accountID string) (auth.MailAccount, error)
		SetProviderGrant(ctx context.Context, ownerUserID, accountID string, grant []byte, renewedAt time.Time) error
		SetProviderGrantRenewedAt(ctx context.Context, ownerUserID, accountID string, renewedAt time.Time) error
	}
	Keyring *secrets.Keyring
}

func (g SealedGrants) LoadGrant(ctx context.Context, userID, accountID string) (string, error) {
	account, err := g.Store.GetMailAccount(ctx, userID, accountID)
	if err != nil {
		return "", err
	}
	if !account.IsProvider() || len(account.ProviderGrantEncrypted) == 0 {
		return "", fmt.Errorf("account %q has no provider grant", accountID)
	}
	refresh, err := g.Keyring.Open(account.ProviderGrantEncrypted, auth.ProviderGrantColumn.AD(account.ID))
	if err != nil {
		return "", fmt.Errorf("account %q: opening the provider grant: %w", accountID, err)
	}
	return string(refresh), nil
}

func (g SealedGrants) SaveGrant(ctx context.Context, userID, accountID, refresh string, renewedAt time.Time) error {
	if refresh == "" {
		return g.Store.SetProviderGrantRenewedAt(ctx, userID, accountID, renewedAt)
	}
	sealed, err := g.Keyring.Seal([]byte(refresh), auth.ProviderGrantColumn.AD(accountID))
	if err != nil {
		return fmt.Errorf("account %q: sealing the provider grant: %w", accountID, err)
	}
	return g.Store.SetProviderGrant(ctx, userID, accountID, sealed, renewedAt)
}
