package auth

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// AccessTokenTTL is how long a minted access token remains valid (see this
// file's package doc note in service.go/auth_handlers.go: short-lived,
// stateless, self-verifying, distinct from the much longer-lived session
// cookie -- the two-tier auth design this package now implements).
const AccessTokenTTL = 10 * time.Minute

// accessTokenContext goes before the payload in what is signed, so a signature
// made for anything else is never an access token's.
const accessTokenContext = "eigenpost-access-token-v2|"

// AccessTokenClaims is the payload MintAccessToken/VerifyAccessToken embed
// in an access token -- deliberately minimal, mirroring auth.User's fields
// a downstream handler actually needs from request context (UserFromContext).
type AccessTokenClaims struct {
	UserID          string
	IsAdministrator bool
	ExpiresAt       time.Time
	// SecondFactorSetup means the User must set up a second factor before
	// anything but the factor routes.
	SecondFactorSetup bool
	// App is the app the token is good at, "" for any.
	App string
	// SignIn is the User's SignInSubject when the token was minted, so
	// every request can be checked against the sign-in lists without a
	// database query. It is the last field of the
	// payload, so it may contain the separator.
	SignIn string
}

// encodeAccessTokenPayload renders claims into the compact, deterministic
// form MintAccessToken signs and VerifyAccessToken parses back.
func encodeAccessTokenPayload(claims AccessTokenClaims) []byte {
	payload := claims.UserID + "|" + strconv.FormatBool(claims.IsAdministrator) + "|" + strconv.FormatInt(claims.ExpiresAt.Unix(), 10) + "|" + strconv.FormatBool(claims.SecondFactorSetup) + "|" + claims.App + "|" + claims.SignIn
	return []byte(payload)
}

// MintAccessToken signs claims into an opaque, self-verifying bearer token:
// base64url(payload) + "." + base64url(Ed25519 signature). It fails on a signer
// that only checks. Never logs the token, the key, or the payload.
func (e *TokenSigner) MintAccessToken(claims AccessTokenClaims) (string, error) {
	if e.private == nil {
		return "", errCannotSign
	}
	payload := encodeAccessTokenPayload(claims)

	return e.sign(accessTokenContext, payload), nil
}

// grantContexts are accessTokenContext for the proof that someone verified
// themselves, by the actions another service than auth carries out.
var grantContexts = map[VerifyAction]string{
	ActionAppPassword: "eigenpost-app-password-v1|",
	ActionUpgrade:     "eigenpost-upgrade-v1|",
}

// mintGrant signs that userID verified themselves for action, one of
// grantContexts. nonce makes it one of a kind, so it can be used once.
func (e *TokenSigner) mintGrant(action VerifyAction, nonce, userID string, expires time.Time) (string, error) {
	if e.private == nil {
		return "", errCannotSign
	}
	return e.sign(grantContexts[action], []byte(userID+"|"+strconv.FormatInt(expires.Unix(), 10)+"|"+nonce)), nil
}

// checkGrant reports whether token is a mintGrant of userID's for action that still runs.
func (e *TokenSigner) checkGrant(action VerifyAction, token, userID string, now time.Time) bool {
	payload, ok := e.open(grantContexts[action], token)
	if !ok {
		return false
	}
	user, rest, _ := strings.Cut(string(payload), "|")
	expires, _, _ := strings.Cut(rest, "|")
	unix, err := strconv.ParseInt(expires, 10, 64)
	return err == nil && user == userID && time.Unix(unix, 0).After(now)
}

// errCannotSign is a process other than auth asked to sign.
var errCannotSign = errors.New("auth: only the auth service makes tokens, this one checks them")

// sign is payload and its signature under context, as a token.
func (e *TokenSigner) sign(context string, payload []byte) string {
	signature := ed25519.Sign(e.private, append([]byte(context), payload...))
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(signature)
}

// open is the payload of a token sign made under context.
func (e *TokenSigner) open(context, token string) ([]byte, bool) {
	body, sig, ok := strings.Cut(token, ".")
	payload, err := base64.RawURLEncoding.DecodeString(body)
	signature, sigErr := base64.RawURLEncoding.DecodeString(sig)
	public := e.public.Load()
	if !ok || err != nil || sigErr != nil || public == nil || !ed25519.Verify(*public, append([]byte(context), payload...), signature) {
		return nil, false
	}
	return payload, true
}

// VerifyAccessToken verifies token's signature and, if valid, parses its payload -- returning
// ErrInvalidAccessToken for any malformed/unsigned/tampered token, or
// ErrAccessTokenExpired if the signature checks out but claims.ExpiresAt is
// in the past relative to now. Both map to the same externally-visible 401,
// but are kept distinguishable in Go code per this package's existing
// errors.go taxonomy style.
func (e *TokenSigner) VerifyAccessToken(token string, now time.Time) (AccessTokenClaims, error) {
	payload, ok := e.open(accessTokenContext, token)
	if !ok {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}

	claims, ok := parseAccessTokenPayload(string(payload))
	if !ok {
		return AccessTokenClaims{}, ErrInvalidAccessToken
	}

	if now.After(claims.ExpiresAt) {
		return AccessTokenClaims{}, ErrAccessTokenExpired
	}

	return claims, nil
}

// parseAccessTokenPayload reverses encodeAccessTokenPayload.
func parseAccessTokenPayload(payload string) (AccessTokenClaims, bool) {
	// A token with fewer fields is invalid: the client refreshes it through GET /auth/session, which
	// checks the lists and the second factor.
	parts := strings.SplitN(payload, "|", 6)
	if len(parts) != 6 {
		return AccessTokenClaims{}, false
	}

	userID := parts[0]
	if userID == "" {
		return AccessTokenClaims{}, false
	}

	isAdministrator, err := strconv.ParseBool(parts[1])
	if err != nil {
		return AccessTokenClaims{}, false
	}

	expiresAtUnix, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return AccessTokenClaims{}, false
	}

	setup, err := strconv.ParseBool(parts[3])
	if err != nil {
		return AccessTokenClaims{}, false
	}

	return AccessTokenClaims{
		UserID:            userID,
		IsAdministrator:   isAdministrator,
		ExpiresAt:         time.Unix(expiresAtUnix, 0),
		SecondFactorSetup: setup,
		App:               parts[4],
		SignIn:            parts[5],
	}, true
}
