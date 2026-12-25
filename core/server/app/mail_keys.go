package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/eigenpost/eigenpost/core/server/changes"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/secrets"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WebmailKeyColumn is where the webmail's key at the bundled mail server is
// kept. The table holds one row, id 1.
var WebmailKeyColumn = secrets.Column{Table: "webmail_mail_key", Name: "key_sealed", IDColumn: "id"}

// AuthKeyColumn is WebmailKeyColumn for auth's key, which sets passwords and
// changes second factors: the webmail's database user can't read its table.
var AuthKeyColumn = secrets.Column{Table: "auth_mail_key", Name: "key_sealed", IDColumn: "id"}

// mailKey keeps the key a service signs in to the bundled mail server with. The
// mail server has one of each kind at a time, and a new one ends the one before,
// so it is made once, by the admin, and handed over through the database.
type mailKey struct {
	column  secrets.Column
	url     string
	make    func(ctx context.Context) (string, error) // nil outside the admin, which is asked for it
	keyring *secrets.Keyring
	// Set once the database is open, before the mail server is called.
	pool    *pgxpool.Pool
	notices *changes.Notices
}

// another is the stored key, or where that is refused or there is none, a new
// one. Only the admin can make one: another service asks for it and fails meanwhile.
func (k *mailKey) another(ctx context.Context, refused string) (string, error) {
	if k.pool == nil {
		return "", &mailadmin.ErrUnavailable{Err: errors.New("the mail server key is in the database, which isn't open")}
	}
	if k.make == nil {
		key, err := k.stored(ctx, k.pool)
		if err != nil {
			return "", err
		}
		if key == "" || key == refused {
			k.notices.Announce(ctx, changes.MailKey, "")
			return "", &mailadmin.ErrUnavailable{Err: errors.New("waiting for the admin service to make a mail server key")}
		}
		return key, nil
	}

	tx, err := k.pool.Begin(ctx)
	if err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // after a commit it does nothing, and a failure is returned already
	// One service at a time: each new key ends the one another just made.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, k.column.Table); err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	if key, err := k.stored(ctx, tx); err == nil && key != "" && key != refused {
		return key, nil
	}
	key, err := k.make(ctx)
	if err != nil {
		return "", err
	}
	sealed, err := k.keyring.Seal([]byte(key), k.column.AD("1"))
	if err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO `+k.column.Table+` (key_sealed) VALUES ($1)
		ON CONFLICT (id) DO UPDATE SET key_sealed = EXCLUDED.key_sealed, made_at = now()`, sealed); err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	return key, nil
}

// stored is the key in the database, "" for none.
func (k *mailKey) stored(ctx context.Context, db interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}) (string, error) {
	var sealed []byte
	if err := db.QueryRow(ctx, `SELECT key_sealed FROM `+k.column.Table).Scan(&sealed); errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	key, err := k.keyring.Open(sealed, k.column.AD("1"))
	if err != nil {
		return "", fmt.Errorf("mail server key: %w", err)
	}
	return string(key), nil
}

// check has a key the mail server takes stored: at the admin's start, and when a
// service asks because the mail server refused it the stored one.
func (k *mailKey) check(ctx context.Context) error {
	key, err := k.stored(ctx, k.pool)
	if err == nil && key != "" {
		// A client of its own, so the key is tried and not a session from before.
		trial, err := mailadmin.NewMox(k.url, key)
		if err != nil {
			return err
		}
		if _, err := trial.Domains(ctx); !errors.Is(err, mailadmin.ErrForbidden) {
			return err
		}
	}
	// One that can't be opened is replaced like one that is refused.
	_, err = k.another(ctx, key)
	return err
}
