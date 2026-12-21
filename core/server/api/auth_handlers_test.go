package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api/apitest"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap"
)

func loginRequestJSON() string {
	return `{"email": "alice@example.com", "password": "hunter2"}`
}

func TestHandleLogin_OK_SetsSessionCookie(t *testing.T) {
	t.Parallel()
	expires := time.Now().Add(time.Hour)
	svc := &apitest.FakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			if req.Email != "alice@example.com" || req.Password != "hunter2" {
				t.Errorf("Login got req = %+v, unexpected", req)
			}
			return auth.LoginResult{Session: auth.Session{
				Token:     "sesstoken",
				UserID:    "user-1",
				ExpiresAt: expires,
			}}, nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Status string `json:"status"`
		UserID string `json:"userId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Status != "ok" || body.UserID != "user-1" {
		t.Fatalf("body = %+v, want status=ok userId=user-1", body)
	}

	res := rec.Result()
	var found *http.Cookie
	for _, c := range res.Cookies() {
		if c.Name == "eigenpost_session" {
			found = c
		}
	}
	if found == nil {
		t.Fatalf("expected a session cookie to be set")
	}
	if found.Value != "sesstoken" {
		t.Errorf("cookie value = %q, want %q", found.Value, "sesstoken")
	}
	if !found.HttpOnly || !found.Secure {
		t.Errorf("cookie must be HttpOnly and Secure")
	}
}

func TestHandleLogin_TwoFactorRequired_NoCookieSet(t *testing.T) {
	t.Parallel()
	svc := &apitest.FakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, &auth.ErrTwoFactorRequired{PendingLoginToken: "pending-token-123"}
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		Status            string `json:"status"`
		PendingLoginToken string `json:"pendingLoginToken"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Status != "two_factor_required" || body.PendingLoginToken != "pending-token-123" {
		t.Fatalf("body = %+v, want status=two_factor_required pendingLoginToken=pending-token-123", body)
	}

	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("expected no cookie to be set when 2FA is required")
	}
}

func TestHandleLogin_InvalidCredentials(t *testing.T) {
	t.Parallel()
	svc := &apitest.FakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, auth.ErrInvalidCredentials
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}

	var body apitest.APIErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "invalid_credentials" {
		t.Errorf("error code = %q, want %q", body.Error, "invalid_credentials")
	}
}

func TestHandleLogin_IMAPUnavailable(t *testing.T) {
	t.Parallel()
	svc := &apitest.FakeAuthService{
		LoginFunc: func(req auth.LoginRequest) (auth.LoginResult, error) {
			return auth.LoginResult{}, &imap.ErrUnavailable{Err: errors.New("dial tcp: connection refused")}
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(loginRequestJSON()))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadGateway, rec.Body.String())
	}

	var body apitest.APIErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "imap_unavailable" {
		t.Errorf("error code = %q, want %q", body.Error, "imap_unavailable")
	}
}

// TestHandleLogin_RejectsOtherFields: the body is {email, password} only;
// the removed server fields, or any
// other field, are a malformed request and never reach the service.
func TestHandleLogin_RejectsOtherFields(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
	}{
		{"old body", `{"imapHost":"imap.example.com","imapPort":993,"imapTlsMode":"tls","imapUsername":"alice@example.com","imapPassword":"hunter2"}`},
		{"new body plus a server field", `{"email":"alice@example.com","password":"hunter2","imapHost":"imap.example.org"}`},
		{"unknown field", `{"email":"alice@example.com","password":"hunter2","remember":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &apitest.FakeAuthService{} // LoginFunc unset: must not be called.
			handler := NewAuthHandlers(svc, true)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(tt.body))
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			var body apitest.APIErrorBody
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if body.Error != "invalid_request" {
				t.Errorf("error code = %q, want invalid_request", body.Error)
			}
		})
	}
}

func TestHandleLogout_NoContent_ClearsCookie(t *testing.T) {
	t.Parallel()
	var gotToken string
	svc := &apitest.FakeAuthService{
		LogoutFunc: func(token string) error {
			gotToken = token
			return nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: "eigenpost_session", Value: "sesstoken"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if gotToken != "sesstoken" {
		t.Errorf("Logout got token = %q, want %q", gotToken, "sesstoken")
	}

	var cleared *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "eigenpost_session" {
			cleared = c
		}
	}
	if cleared == nil {
		t.Fatalf("expected the session cookie to be cleared")
	}
	if cleared.Value != "" || cleared.MaxAge >= 0 {
		t.Errorf("cleared cookie = %+v, want empty value and negative MaxAge", cleared)
	}
}

func TestHandleLogout_Idempotent_NoCookiePresent(t *testing.T) {
	t.Parallel()
	svc := &apitest.FakeAuthService{
		LogoutFunc: func(token string) error {
			t.Fatalf("Logout should not be called when no session cookie is present")
			return nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
}

func TestHandleGetSession_OK(t *testing.T) {
	t.Parallel()
	expires := time.Now().Add(auth.AccessTokenTTL)
	svc := &apitest.FakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			if token != "sesstoken" {
				t.Errorf("CurrentUser got token = %q, want %q", token, "sesstoken")
			}
			return auth.User{ID: "user-1", IsAdministrator: true, TwoFactorEnabled: true}, nil
		},
		MintAccessTokenFunc: func(user auth.User) (string, time.Time, error) {
			if user.ID != "user-1" {
				t.Errorf("MintAccessToken got user.ID = %q, want %q", user.ID, "user-1")
			}
			return "fresh-access-token", expires, nil
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: "eigenpost_session", Value: "sesstoken"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var body struct {
		UserID               string `json:"userId"`
		IsAdministrator      bool   `json:"isAdministrator"`
		TwoFactorEnabled     bool   `json:"twoFactorEnabled"`
		AccessToken          string `json:"accessToken"`
		AccessTokenExpiresAt string `json:"accessTokenExpiresAt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.UserID != "user-1" || !body.IsAdministrator || !body.TwoFactorEnabled {
		t.Fatalf("body = %+v, unexpected", body)
	}
	if body.AccessToken != "fresh-access-token" {
		t.Errorf("accessToken = %q, want %q", body.AccessToken, "fresh-access-token")
	}
	if body.AccessTokenExpiresAt == "" {
		t.Errorf("expected a non-empty accessTokenExpiresAt")
	}
}

// The webmail's address comes only while a second factor must be set up, and
// only when one is configured.
func TestHandleGetSession_WebmailURLWhileSetupRequired(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		setup   bool
		webmail string
		want    any
	}{
		{"setup required", true, "https://mail.example.com", "https://mail.example.com"},
		{"no factor needed", false, "https://mail.example.com", nil},
		{"no webmail configured", true, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc := &apitest.FakeAuthService{
				CurrentUserFunc: func(string) (auth.User, error) {
					return auth.User{ID: "user-1", IsAdministrator: true, SecondFactorSetup: tc.setup}, nil
				},
				MintAccessTokenFunc: func(auth.User) (string, time.Time, error) {
					return "token", time.Now().Add(auth.AccessTokenTTL), nil
				},
			}
			handler := NewAuthHandlers(svc, true, WithWebmail(func() string { return tc.webmail }))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
			req.AddCookie(&http.Cookie{Name: "eigenpost_session", Value: "sesstoken"})
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
			}
			if got := body["webmailUrl"]; got != tc.want {
				t.Errorf("webmailUrl = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestHandleGetSession_Unauthenticated_NoCookie(t *testing.T) {
	t.Parallel()
	svc := &apitest.FakeAuthService{}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}

	var body apitest.APIErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("json.Unmarshal: %v; body = %s", err, rec.Body.String())
	}
	if body.Error != "unauthenticated" {
		t.Errorf("error code = %q, want %q", body.Error, "unauthenticated")
	}
}

func TestHandleGetSession_Unauthenticated_InvalidSession(t *testing.T) {
	t.Parallel()
	svc := &apitest.FakeAuthService{
		CurrentUserFunc: func(token string) (auth.User, error) {
			return auth.User{}, auth.ErrUnauthenticated
		},
	}
	handler := NewAuthHandlers(svc, true)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: "eigenpost_session", Value: "bogus"})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body = %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
	}
}
