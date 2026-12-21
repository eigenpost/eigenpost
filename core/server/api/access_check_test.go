package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/api/apitest"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
)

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
		{"allowed", apitest.SignInOnly([]string{"example.com"}), "alice@example.com", true},
		{"blocked address", []config.AccessRuleInput{apitest.SignInRule("alice@example.com", false)}, "alice@example.com", false},
		{"not on the allow list", apitest.SignInOnly([]string{"example.org"}), "alice@example.com", false},
		{"wildcard allow", apitest.SignInOnly([]string{"*.example.net"}), "alice@mail.example.net", true},
		{"wildcard allow, bare domain", apitest.SignInOnly([]string{"*.example.net"}), "alice@example.net", false},
		{"block wins over allow", apitest.SignInOnly([]string{"example.com"}, "bob@example.com"), "bob@example.com", false},
		{"legacy user without address, allow list", apitest.SignInOnly([]string{"example.com"}), "test", false},
		{"legacy user without address, open lists", nil, "test", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc, err := auth.NewTokenSigner(apitest.TokenKey(t))
			if err != nil {
				t.Fatalf("NewTokenSigner: %v", err)
			}
			ended := &apitest.EndedSessions{}
			check := AccessCheck{Access: apitest.ParseLists(t, tt.lists), Service: ended.Service()}
			reached := false
			h := RequireAccessToken(enc, check)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			}))

			req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
			req.Header.Set("Authorization", "Bearer "+apitest.AccessTokenFor(t, enc, "user-1", tt.signIn))
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if tt.allowed {
				if rec.Code != http.StatusOK || !reached {
					t.Fatalf("status = %d (handler reached %v), want 200", rec.Code, reached)
				}
				if got := ended.Got(); len(got) != 0 {
					t.Errorf("sessions ended for %v, want none", got)
				}
				return
			}
			assertRefused(t, rec, reached)
			if got := ended.Got(); len(got) != 1 || got[0] != "user-1" {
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
	enc, err := auth.NewTokenSigner(apitest.TokenKey(t))
	if err != nil {
		t.Fatalf("NewTokenSigner: %v", err)
	}
	token := apitest.AccessTokenFor(t, enc, "user-1", "alice@example.com")
	serve := func(lists []config.AccessRuleInput, ended *apitest.EndedSessions) (*httptest.ResponseRecorder, bool) {
		reached := false
		h := RequireAccessToken(enc, AccessCheck{Access: apitest.ParseLists(t, lists), Service: ended.Service()})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = true
		}))
		req := httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec, reached
	}

	if rec, reached := serve(apitest.SignInOnly([]string{"example.com"}), &apitest.EndedSessions{}); rec.Code != http.StatusOK || !reached {
		t.Fatalf("before the restart: status = %d, want 200", rec.Code)
	}
	ended := &apitest.EndedSessions{}
	rec, reached := serve(apitest.SignInOnly([]string{"example.com"}, "alice@example.com"), ended)
	assertRefused(t, rec, reached)
	if got := ended.Got(); len(got) != 1 || got[0] != "user-1" {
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
			svc := &apitest.FakeAuthService{CurrentUserFunc: func(token string) (auth.User, error) { return auth.User{}, tc.err }}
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
