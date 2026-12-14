package dnscert

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/secrets"
)

// AccountKeyColumn is where each ACME account's private key is kept, sealed
// with the keyset and bound to its directory.
var AccountKeyColumn = secrets.Column{Table: "acme_accounts", Name: "key_sealed", IDColumn: "directory"}

// ErrNoAccount means no account is kept for a directory yet.
var ErrNoAccount = errors.New("dnscert: no account for this directory")

// PostgresAccounts keeps the sealed account keys in the acme_accounts table.
type PostgresAccounts struct {
	Pool *pgxpool.Pool
}

// AccountKey implements Accounts.
func (p *PostgresAccounts) AccountKey(ctx context.Context, directory string) ([]byte, error) {
	var sealed []byte
	err := p.Pool.QueryRow(ctx, `SELECT key_sealed FROM acme_accounts WHERE directory = $1`, directory).Scan(&sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNoAccount
	}
	if err != nil {
		return nil, fmt.Errorf("dnscert: postgres: read the account: %w", err)
	}
	return sealed, nil
}

// SaveAccountKey implements Accounts. An account already kept stays: two
// first orders at once keep the first.
func (p *PostgresAccounts) SaveAccountKey(ctx context.Context, directory string, sealed []byte) error {
	if _, err := p.Pool.Exec(ctx, `INSERT INTO acme_accounts (directory, key_sealed) VALUES ($1, $2) ON CONFLICT (directory) DO NOTHING`, directory, sealed); err != nil {
		return fmt.Errorf("dnscert: postgres: keep the account: %w", err)
	}
	return nil
}
