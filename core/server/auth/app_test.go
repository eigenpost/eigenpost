package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/imap"
)

// The other services hold auth's public key alone: they check what auth signed and can sign nothing.
func TestTokenVerifierOnlyChecks(t *testing.T) {
	signer, verifier := testTokens(t), NewTokenVerifier()
	now := time.Now()
	token, err := signer.MintAccessToken(AccessTokenClaims{UserID: "u", App: AppAdmin, ExpiresAt: now.Add(time.Minute), SignIn: "a@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.VerifyAccessToken(token, now); !errors.Is(err, ErrInvalidAccessToken) {
		t.Errorf("before the key is known: %v, want ErrInvalidAccessToken", err)
	}
	if err := verifier.UsePublicKey(signer.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if claims, err := verifier.VerifyAccessToken(token, now); err != nil || claims.App != AppAdmin || claims.SignIn != "a@example.com" {
		t.Errorf("claims = %+v, %v", claims, err)
	}
	if token, err := verifier.MintAccessToken(AccessTokenClaims{UserID: "u"}); err == nil {
		t.Errorf("a service that only checks made %q", token)
	}
	if _, err := verifier.mintGrant(ActionAppPassword, "n", "u", now.Add(time.Minute)); err == nil {
		t.Error("a service that only checks made a grant")
	}
	// Neither kind of token passes as the other.
	grant, err := signer.mintGrant(ActionAppPassword, "n", "u", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.VerifyAccessToken(grant, now); !errors.Is(err, ErrInvalidAccessToken) {
		t.Errorf("a grant as an access token: %v", err)
	}
	if verifier.checkGrant(ActionAppPassword, token, "u", now) {
		t.Error("an access token passed as a grant")
	}
	if !verifier.checkGrant(ActionAppPassword, grant, "u", now) || verifier.checkGrant(ActionAppPassword, grant, "v", now) || verifier.checkGrant(ActionAppPassword, grant, "u", now.Add(2*time.Minute)) {
		t.Error("a grant must be good for its person alone, until it expires")
	}
	if verifier.checkGrant(ActionUpgrade, grant, "u", now) {
		t.Error("an app password's grant is good for an upgrade")
	}
}

func TestSessionIsGoodAtItsAppAlone(t *testing.T) {
	svc, _ := newTestService(t, func(context.Context, imap.SessionConfig) error { return nil })
	webmail, admin := WithApp(context.Background(), AppWebmail), WithApp(context.Background(), AppAdmin)
	for _, tc := range []struct {
		name            string
		made, good, bad context.Context
	}{
		{"made at the webmail", webmail, webmail, admin},
		{"made at the admin app", admin, admin, webmail},
		{"made by a request that names none", context.Background(), webmail, admin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			login, err := svc.Login(tc.made, sampleLoginRequest())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.CurrentUser(tc.good, login.Session.Token); err != nil {
				t.Errorf("at its own app: %v", err)
			}
			if _, err := svc.CurrentUser(tc.bad, login.Session.Token); !errors.Is(err, ErrUnauthenticated) {
				t.Errorf("at the other: %v, want ErrUnauthenticated", err)
			}
		})
	}
}
