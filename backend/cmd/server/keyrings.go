package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/core/server/secrets"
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
