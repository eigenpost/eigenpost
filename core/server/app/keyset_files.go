package app

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/secrets"
)

// ensureKeyset makes the keyset when it doesn't exist yet, as `keys init`
// does, so a new install needs no command before its first start. It returns
// where the keyset is.
func ensureKeyset(logger *slog.Logger) (string, error) {
	path := secrets.Path()
	if path == "" {
		return "", fmt.Errorf("neither %s nor %s is set", secrets.KeysetFileEnvVar, secrets.DataDirEnvVar)
	}
	if _, err := os.Stat(path); err == nil {
		return path, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("keyset file %s can't be read: %w", path, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("keyset folder: %w", err)
	}
	var out bytes.Buffer
	if err := KeysInit(path, &out); err != nil {
		return "", err
	}
	// KeysInit prints "raw <id>" and "primary <id>": ids, never keys.
	attrs := []any{"path", path}
	for line := range strings.Lines(out.String()) {
		if name, id, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			attrs = append(attrs, name, id)
		}
	}
	logger.Info("keyset created; back it up with the database", attrs...)
	return path, nil
}

// DataDir is where the server keeps its own files: EIGENPOST_DATA_DIR, else the
// keyset's folder.
func DataDir(keysetPath string) string {
	if dir := os.Getenv(secrets.DataDirEnvVar); dir != "" {
		return dir
	}
	return filepath.Dir(keysetPath)
}

// KeysInit writes the first keyset: the master key, so what it sealed still
// opens, and a new primary for everything sealed from now on.
func KeysInit(out string, stdout io.Writer) error {
	master, err := auth.MasterKeyFromEnv()
	if err != nil {
		return err
	}
	h, rawID, primaryID, err := secrets.InitKeyset(master)
	if err != nil {
		return err
	}
	if err := secrets.CreateFile(out, h); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "raw %s\nprimary %s\n", secrets.FormatKeyID(rawID), secrets.FormatKeyID(primaryID))
	return nil
}
