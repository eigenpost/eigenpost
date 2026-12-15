package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/access"
	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
)

// storedRules is a configuration with the access rules stored, no bundled
// server.
func storedRules(t *testing.T, rules []config.AccessRuleInput) *config.Config {
	t.Helper()
	cfg, err := config.Parse(nil)
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	stored, err := config.NewAccessRules(rules, false)
	if err != nil {
		t.Fatalf("config.NewAccessRules: %v", err)
	}
	if err := cfg.Apply(config.Overrides{Access: &stored}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return cfg
}

// parseLists is an evaluator over the stored rules.
func parseLists(t *testing.T, rules []config.AccessRuleInput) access.Evaluator {
	t.Helper()
	return access.Evaluator{Config: storedRules(t, rules)}
}

// signInRule lets match sign in or not; adding stays on.
func signInRule(match string, signIn bool) config.AccessRuleInput {
	return config.AccessRuleInput{Match: match, SignIn: signIn, AddAccount: true}
}

// signInOnly lets only matches sign in, less the refuse ones.
func signInOnly(matches []string, refuse ...string) []config.AccessRuleInput {
	out := []config.AccessRuleInput{signInRule(config.AccessAll, false)}
	for _, m := range matches {
		out = append(out, signInRule(m, true))
	}
	for _, m := range refuse {
		out = append(out, signInRule(m, false))
	}
	return out
}

// endedSessions records EndSessions calls on a fakeAuthService.
type endedSessions struct {
	mu    sync.Mutex
	users []string
}

func (e *endedSessions) service() *fakeAuthService {
	return &fakeAuthService{EndSessionsFunc: func(userID string) error {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.users = append(e.users, userID)
		return nil
	}}
}

func (e *endedSessions) got() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.users...)
}

// expiresSessionCookie reports whether rec's response clears the session
// cookie, as logout does.
func expiresSessionCookie(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge < 0 && c.Value == "" {
			return true
		}
	}
	return false
}

func accessTokenFor(t *testing.T, enc *auth.TokenSigner, userID, signIn string) string {
	t.Helper()
	token, err := enc.MintAccessToken(auth.AccessTokenClaims{UserID: userID, ExpiresAt: time.Now().Add(auth.AccessTokenTTL), SignIn: signIn})
	if err != nil {
		t.Fatalf("MintAccessToken: %v", err)
	}
	return token
}

// TestRequireAccessToken_SignInLists checks each request's User against the
// lists loaded at start, without the database: a refused User gets 401
// unauthenticated, every session ended and the cookie expired.
func TestRequireAccessToken_SignInLists(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		lists   []config.AccessRuleInput
		signIn  string
		allowed bool
	}{
		{"open lists", nil, "alice@example.com", true},
		{"allowed", signInOnly([]string{"example.com"}), "alice@example.com", true},
		{"blocked address", []config.AccessRuleInput{signInRule("alice@example.com", false)}, "alice@example.com", false},
		{"not on the allow list", signInOnly([]string{"example.org"}), "alice@example.com", false},
		{"wildcard allow", signInOnly([]string{"*.example.net"}), "alice@mail.example.net", true},
		{"wildcard allow, bare domain", signInOnly([]string{"*.example.net"}), "alice@example.net", false},
		{"block wins over allow", signInOnly([]string{"example.com"}, "bob@example.com"), "bob@example.com", false},
		{"legacy user without address, allow list", signInOnly([]string{"example.com"}), "test", false},
		{"legacy user without address, open lists", nil, "test", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc, err := auth.NewTokenSigner(middlewareTestKey(t))
			if err != nil {
				t.Fatalf("NewTokenSigner: %v", err)
			}
			ended := &endedSessions{}
			check := AccessCheck{Access: parseLists(t, tt.lists), Service: ended.service()}
			reached := false
			h := RequireAccessToken(enc, check)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
			req.Header.Set("Authorization", "Bearer "+accessTokenFor(t, enc, "user-1", tt.signIn))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if tt.allowed {
				if rec.Code != http.StatusOK || !reached {
					t.Fatalf("status = %d (handler reached %v), want 200", rec.Code, reached)
				}
				if got := ended.got(); len(got) != 0 {
					t.Errorf("sessions ended for %v, want none", got)
				}
				return
			}
			assertRefused(t, rec, reached)
			if got := ended.got(); len(got) != 1 || got[0] != "user-1" {
				t.Errorf("sessions ended for %v, want [user-1]", got)
			}
		})
	}
}

func assertRefused(t *testing.T, rec *httptest.ResponseRecorder, reached bool) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized || reached {
		t.Fatalf("status = %d (handler reached %v), want 401", rec.Code, reached)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body["error"] != "unauthenticated" {
		t.Errorf("error = %v, want unauthenticated", body["error"])
	}
	if !expiresSessionCookie(rec) {
		t.Error("session cookie not expired")
	}
}

// TestRequireAccessToken_RemovedAfterRestart: a token minted before a
// restart stays valid for its 10 minutes, but the new start's lists refuse
// its User at once.
func TestRequireAccessToken_RemovedAfterRestart(t *testing.T) {
	t.Parallel()
	enc, err := auth.NewTokenSigner(middlewareTestKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	token := accessTokenFor(t, enc, "user-1", "alice@example.com")
	serve := func(lists []config.AccessRuleInput, ended *endedSessions) (*httptest.ResponseRecorder, bool) {
		reached := false
		h := RequireAccessToken(enc, AccessCheck{Access: parseLists(t, lists), Service: ended.service()})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec, reached
	}

	if rec, reached := serve(signInOnly([]string{"example.com"}), &endedSessions{}); rec.Code != http.StatusOK || !reached {
		t.Fatalf("before the restart: status = %d, want 200", rec.Code)
	}
	ended := &endedSessions{}
	rec, reached := serve(signInOnly([]string{"example.com"}, "alice@example.com"), ended)
	assertRefused(t, rec, reached)
	if got := ended.got(); len(got) != 1 || got[0] != "user-1" {
		t.Errorf("sessions ended for %v, want [user-1]", got)
	}
}

// TestGetSession_SignInRefusedExpiresCookie: the refresh endpoint answers 401
// and expires the cookie of a refused User, whose sessions CurrentUser has
// already deleted. Any other failure leaves the cookie alone.
func TestGetSession_SignInRefusedExpiresCookie(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err     error
		expires bool
	}{
		{auth.ErrSignInRefused, true},
		{fmt.Errorf("lookup: %w", auth.ErrSignInRefused), true},
		{auth.ErrUnauthenticated, false},
	} {
		t.Run(tc.err.Error(), func(t *testing.T) {
			svc := &fakeAuthService{CurrentUserFunc: func(token string) (auth.User, error) { return auth.User{}, tc.err }}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
			req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "old-session"})
			rec := httptest.NewRecorder()
			NewAuthHandlers(svc, true).ServeHTTP(rec, req)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", rec.Code)
			}
			if got := expiresSessionCookie(rec); got != tc.expires {
				t.Errorf("cookie expired = %v, want %v", got, tc.expires)
			}
		})
	}
}
