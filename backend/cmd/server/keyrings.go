package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"

	"github.com/eigenpost/webmail/core/server/secrets"
	"github.com/jackc/pgx/v5/pgxpool"
)

// keyFile is a keyring and the file it was read from.
type keyFile struct {
	*secrets.Keyring
	path string
}

// keyrings are the two keysets stored secrets are sealed with. The admin's
// seals what the webmail never opens (the DNS token, the certificate account
// key, the import passwords), so the webmail's alone can't read those.
// Everything else, the secrets both sides open among it, is the webmail's.
type keyrings struct {
	webmail, admin keyFile
}

// loadKeyrings reads both keysets. Before the server has made the admin's, the
// webmail's stands in for it.
func loadKeyrings() (keyrings, error) {
	webmail, err := secrets.FromEnv()
	if err != nil {
		return keyrings{}, err
	}
	k := keyrings{webmail: keyFile{webmail, secrets.Path()}}
	k.admin = k.webmail
	path := secrets.AdminPath()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	admin, err := secrets.LoadFile(path)
	if err != nil {
		return keyrings{}, err
	}
	k.admin = keyFile{admin, path}
	return k, nil
}

// ensureAdminKeyset makes the admin's keyset when it doesn't exist yet. Where
// the keys folder isn't writable, the webmail's goes on sealing everything.
func ensureAdminKeyset(logger *slog.Logger) error {
	path := secrets.AdminPath()
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("admin keyset file %s can't be read: %w", path, err)
	}
	h, err := secrets.Generate()
	if err != nil {
		return err
	}
	if err := secrets.CreateFile(path, h); err != nil {
		logger.Warn("the admin's keyset could not be made; the webmail's seals the admin's secrets too. Make the keys folder writable and restart", "error", err)
		return nil
	}
	logger.Info("admin keyset created; back it up with the database", "path", path)
	return nil
}

// files is each keyset once.
func (k keyrings) files() []keyFile {
	if k.admin.Keyring == k.webmail.Keyring {
		return []keyFile{k.webmail}
	}
	return []keyFile{k.webmail, k.admin}
}

// of is the keyset that seals col's values.
func (k keyrings) of(col sealedColumn) keyFile {
	if col.admin {
		return k.admin
	}
	return k.webmail
}

// open opens a value of col and says which keyset did. One of the admin's may
// still be sealed by the webmail's, from before there were two.
func (k keyrings) open(col sealedColumn, sealed, ad []byte) (plain []byte, by keyFile, err error) {
	by = k.of(col)
	if plain, err = by.Open(sealed, ad); err == nil || !col.admin {
		return plain, by, err
	}
	if plain, webmailErr := k.webmail.Open(sealed, ad); webmailErr == nil {
		return plain, k.webmail, nil
	}
	return nil, by, err
}

// holding is the keyset with key id, the webmail's when none has it.
func (k keyrings) holding(id uint32) keyFile {
	if slices.Contains(keysetIDs(k.admin.Handle()), id) {
		return k.admin
	}
	return k.webmail
}

// moveAdminSecrets seals the admin's secrets with the admin's keyset, where
// the webmail's sealed them before there were two. It runs before anything
// reads them, and again on each start changes nothing.
func moveAdminSecrets(ctx context.Context, pool *pgxpool.Pool, keys keyrings, logger *slog.Logger) error {
	if len(keys.files()) == 1 {
		return nil
	}
	for _, col := range sealedColumns() {
		if !col.admin {
			continue
		}
		counts, err := rotateColumn(ctx, pool, keys, col, rotateBatch, nil)
		if err != nil {
			return fmt.Errorf("%s: %w", col, err)
		}
		if counts.resealed > 0 {
			logger.Info("keys: sealed with the admin's keyset", "column", col.String(), "values", counts.resealed)
		}
		if counts.unreadable > 0 {
			logger.Warn("keys: values no key opens; enter them again in the admin app", "column", col.String(), "values", counts.unreadable)
		}
	}
	return nil
}
