package release

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresMailed keeps the last version mailed in the version_mailed table.
type PostgresMailed struct {
	Pool *pgxpool.Pool
}

// MailedVersion implements MailedStore.
func (p *PostgresMailed) MailedVersion(ctx context.Context) (string, error) {
	var v string
	err := p.Pool.QueryRow(ctx, `SELECT version FROM version_mailed WHERE id = 1`).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("release: postgres: read: %w", err)
	}
	return v, nil
}

// SetMailedVersion implements MailedStore.
func (p *PostgresMailed) SetMailedVersion(ctx context.Context, version string) error {
	_, err := p.Pool.Exec(ctx, `INSERT INTO version_mailed (id, version) VALUES (1, $1)
		ON CONFLICT (id) DO UPDATE SET version = excluded.version`, version)
	if err != nil {
		return fmt.Errorf("release: postgres: save: %w", err)
	}
	return nil
}
