package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/eigenpost/eigenpost/core/server/secrets"
)

// masterKeyEnvVar is the environment variable holding the base64-encoded
// 32-byte master key. It signs access tokens, and `keys init` imports it into
// the keyset so the values it sealed before the keyset existed still open.
const masterKeyEnvVar = "EIGENPOST_MASTER_KEY"

// loadMasterKey reads and decodes EIGENPOST_MASTER_KEY. It never logs the raw
// env var value, the decoded key, or any error text containing it -- only
// generic failure descriptions.
func loadMasterKey() ([]byte, error) {
	encoded := os.Getenv(masterKeyEnvVar)
	if encoded == "" {
		return nil, fmt.Errorf("auth: crypto: %s is not set", masterKeyEnvVar)
	}

	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("auth: crypto: %s is not valid base64", masterKeyEnvVar)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("auth: crypto: %s must decode to exactly 32 bytes (AES-256), got %d", masterKeyEnvVar, len(key))
	}
	return key, nil
}

// MasterKeyFromEnv is the decoded EIGENPOST_MASTER_KEY, for `keys init`.
func MasterKeyFromEnv() ([]byte, error) {
	return loadMasterKey()
}

// The sealed columns this package stores. Each value's associated data names
// its column and row, so a value moved elsewhere doesn't open.
var (
	IMAPSecretColumn        = secrets.Column{Table: "mail_accounts", Name: "imap_secret_encrypted", IDColumn: "id"}
	SMTPSecretColumn        = secrets.Column{Table: "mail_accounts", Name: "smtp_secret_encrypted", IDColumn: "id"}
	SieveSecretColumn       = secrets.Column{Table: "mail_accounts", Name: "sieve_secret_encrypted", IDColumn: "id"}
	ProviderGrantColumn     = secrets.Column{Table: "mail_accounts", Name: "provider_grant_encrypted", IDColumn: "id"}
	TOTPSecretColumn        = secrets.Column{Table: "two_factor_credentials", Name: "totp_secret_encrypted", IDColumn: "user_id"}
	PendingTOTPSecretColumn = secrets.Column{Table: "two_factor_credentials", Name: "pending_secret_encrypted", IDColumn: "user_id"}
	// CalendarLinkPasswordColumn is the password of a calendar account linked without mail.
	CalendarLinkPasswordColumn = secrets.Column{Table: "calendar_links", Name: "password_encrypted", IDColumn: "id"}
	// IdentityRefreshColumn is an eigenpost account's refresh token at the
	// bundled server's identity service.
	IdentityRefreshColumn = secrets.Column{Table: "mail_accounts", Name: "identity_refresh_encrypted", IDColumn: "id"}
)

// SealedColumns lists every sealed column this package stores, for rotation.
func SealedColumns() []secrets.Column {
	return []secrets.Column{IMAPSecretColumn, SMTPSecretColumn, SieveSecretColumn, ProviderGrantColumn, IdentityRefreshColumn, TOTPSecretColumn, PendingTOTPSecretColumn, CalendarLinkPasswordColumn}
}

// grantAD binds the password a verification grant holds to its user. The
// grant lives in memory only, so it has no row.
func grantAD(userID string) []byte {
	return []byte("grant:" + userID)
}

// NewRowID is a random (version 4) UUID. Rows whose secrets are sealed get
// their id here, before the insert, because the associated data names it.
func NewRowID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("auth: row id: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// TokenSigner signs and checks access tokens. Only auth's has the private key;
// the other services' only check, with the public one.
type TokenSigner struct {
	private ed25519.PrivateKey
	public  atomic.Pointer[ed25519.PublicKey]
}

// NewTokenSigner signs with the key made from a 32-byte seed.
func NewTokenSigner(seed []byte) (*TokenSigner, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("auth: crypto: the access token key must be exactly %d bytes, got %d", ed25519.SeedSize, len(seed))
	}
	s := &TokenSigner{private: ed25519.NewKeyFromSeed(seed)}
	return s, s.UsePublicKey(s.private.Public().(ed25519.PublicKey))
}

// NewTokenVerifier only checks tokens, and refuses every one until UsePublicKey.
func NewTokenVerifier() *TokenSigner { return &TokenSigner{} }

// PublicKey is what others check this signer's tokens with, nil without one.
func (e *TokenSigner) PublicKey() []byte {
	if key := e.public.Load(); key != nil {
		return *key
	}
	return nil
}

// UsePublicKey checks tokens with key from now on.
func (e *TokenSigner) UsePublicKey(key []byte) error {
	if len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("auth: crypto: the access token public key must be exactly %d bytes, got %d", ed25519.PublicKeySize, len(key))
	}
	public := ed25519.PublicKey(bytes.Clone(key))
	e.public.Store(&public)
	return nil
}
