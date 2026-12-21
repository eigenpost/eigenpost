package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/changes"
	"github.com/eigenpost/eigenpost/core/server/secrets"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// tokenKeyName is the file, in auth's data folder, with the key access tokens are
// signed with. It isn't derived from the master key: the webmail's keyset holds
// that one, for what was sealed before keysets.
const tokenKeyName = "access-token-key"

func tokenKeyPath() string { return filepath.Join(DataDir(secrets.Path()), tokenKeyName) }

// loadTokens is auth's signing key, or for the other services, which must not
// be able to read that one, what only checks.
func loadTokens(logger *slog.Logger, service Service) (*auth.TokenSigner, error) {
	if service == Auth {
		return loadTokenSigner(logger)
	}
	if f, err := os.Open(tokenKeyPath()); err == nil {
		return nil, errors.Join(fmt.Errorf("%s is the auth service's: this one must not be able to read it", tokenKeyPath()), f.Close())
	}
	return auth.NewTokenVerifier(), nil
}

// shareTokenKey publishes auth's public key, or has this service check tokens
// with the one auth published, now and whenever it changes.
func (s *Server) shareTokenKey() error {
	ctx, cancel := context.WithTimeout(s.Jobs, 10*time.Second)
	defer cancel()
	if s.Service == Auth {
		return publishTokenKey(ctx, s.DBPool, s.Tokens)
	}
	s.Notices.On(changes.TokenKey, func(ctx context.Context, _ string) error { return readTokenKey(ctx, s.DBPool, s.Tokens) })
	return readTokenKey(ctx, s.DBPool, s.Tokens)
}

// loadTokenSigner reads auth's signing key, made first when there is none.
func loadTokenSigner(logger *slog.Logger) (*auth.TokenSigner, error) {
	path := tokenKeyPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		seed := make([]byte, 32)
		if _, err := rand.Read(seed); err != nil {
			return nil, err
		}
		data = []byte(base64.StdEncoding.EncodeToString(seed) + "\n")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("access token key: %w", err)
		}
		if err := writeNew(path, data); err != nil {
			return nil, fmt.Errorf("access token key: %w", err)
		}
		logger.Info("access token key created", "path", path)
	} else if err != nil {
		return nil, fmt.Errorf("access token key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(data)))
	if err != nil {
		return nil, fmt.Errorf("access token key: %s isn't base64", path) // the error itself can quote the key
	}
	signer, err := auth.NewTokenSigner(seed)
	if err != nil {
		return nil, fmt.Errorf("access token key: %s: %w", path, err)
	}
	return signer, nil
}

// writeNew writes a file only its owner reads, failing where there is one.
func writeNew(path string, data []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if _, err := f.Write(data); err != nil {
		return err
	}
	return f.Sync()
}

// publishTokenKey puts the signer's public key where the other services read it.
func publishTokenKey(ctx context.Context, db *pgxpool.Pool, signer *auth.TokenSigner) error {
	if _, err := db.Exec(ctx, `INSERT INTO access_token_key (public_key) VALUES ($1)
		ON CONFLICT (id) DO UPDATE SET public_key = EXCLUDED.public_key, made_at = now()
		WHERE access_token_key.public_key <> EXCLUDED.public_key`, signer.PublicKey()); err != nil {
		return fmt.Errorf("publish the access token key: %w", err)
	}
	return nil
}

// readTokenKey has verifier check tokens with the key auth published, none while
// auth hasn't started yet: every token is refused until then.
func readTokenKey(ctx context.Context, db *pgxpool.Pool, verifier *auth.TokenSigner) error {
	var key []byte
	if err := db.QueryRow(ctx, `SELECT public_key FROM access_token_key`).Scan(&key); errors.Is(err, pgx.ErrNoRows) {
		return nil
	} else if err != nil {
		return fmt.Errorf("read the access token key: %w", err)
	}
	return verifier.UsePublicKey(key)
}
