package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/core/server/secrets"
)

// KeyFile is a keyring and the file it was read from.
type KeyFile struct {
	*secrets.Keyring
	Path string
}

// keyrings are the two keysets stored secrets are sealed with. The admin's
// seals what the webmail never opens (the DNS token, the certificate account
// key, the import passwords), so the webmail's alone can't read those.
// Everything else, the secrets both sides open among it, is the webmail's.
type Keyrings struct {
	Webmail, Admin KeyFile
}

// LoadKeyrings reads both keysets. Before the server has made the admin's, the
// webmail's stands in for it.
func LoadKeyrings() (Keyrings, error) {
	webmail, err := secrets.FromEnv()
	if err != nil {
		return Keyrings{}, err
	}
	k := Keyrings{Webmail: KeyFile{webmail, secrets.Path()}}
	k.Admin = k.Webmail
	path := secrets.AdminPath()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return k, nil
	}
	admin, err := secrets.LoadFile(path)
	if err != nil {
		return Keyrings{}, err
	}
	k.Admin = KeyFile{admin, path}
	return k, nil
}

// EnsureAdminKeyset makes the admin's keyset when it doesn't exist yet. Where
// the keys folder isn't writable, the webmail's goes on sealing everything.
func EnsureAdminKeyset(logger *slog.Logger) error {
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
func (k Keyrings) Files() []KeyFile {
	if k.Admin.Keyring == k.Webmail.Keyring {
		return []KeyFile{k.Webmail}
	}
	return []KeyFile{k.Webmail, k.Admin}
}
