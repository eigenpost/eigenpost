package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
)

// authServer is auth with next behind it, as the other services reach it.
func authServer(t *testing.T, next http.HandlerFunc) *url.URL {
	t.Helper()
	srv := httptest.NewServer(FromServices(next))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPassToAuth(t *testing.T) {
	var app, host string
	var adminsOnly bool
	var client netip.Addr
	target := authServer(t, func(w http.ResponseWriter, r *http.Request) {
		app, adminsOnly, client, host = auth.AppFrom(r.Context()), auth.IsAdministratorsOnly(r.Context()), ClientIP(r), r.Host
	})
	trusted := []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}
	for _, tc := range []struct {
		app       string
		adminOnly bool
	}{{auth.AppWebmail, false}, {auth.AppAdmin, true}} {
		r := httptest.NewRequest("GET", "http://some.example.com/api/v1/auth/session", nil)
		r.RemoteAddr = "192.0.2.1:1234"
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		// A visitor's own word for either is replaced.
		r.Header.Set(appHeader, appSetup)
		r.Header.Set(clientHeader, "198.51.100.1")
		w := httptest.NewRecorder()
		WithClientAddress(trusted, PassToAuth(target, tc.app)).ServeHTTP(w, r)
		if w.Code != http.StatusOK || app != tc.app || adminsOnly != tc.adminOnly || client.String() != "203.0.113.9" || host != "some.example.com" {
			t.Errorf("%s: answered %d; auth saw app %q, administrators only %t, client %s, host %q", tc.app, w.Code, app, adminsOnly, client, host)
		}
	}

	gone := httptest.NewServer(nil)
	gone.Close()
	u, err := url.Parse(gone.URL)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	PassToAuth(u, auth.AppWebmail).ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/auth/session", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("with auth down: %d, want 503", w.Code)
	}
}

func TestSetupLogin(t *testing.T) {
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	var answer func(w http.ResponseWriter)
	login := SetupLogin(authServer(t, func(w http.ResponseWriter, r *http.Request) {
		if auth.AppFrom(r.Context()) != auth.AppAdmin || auth.IsAdministratorsOnly(r.Context()) {
			t.Error("setup's first administrator isn't one yet, and signs in at the admin app")
		}
		answer(w)
	}))
	req := auth.LoginRequest{Email: "a@example.com", Password: "p", ClientIP: netip.MustParseAddr("203.0.113.9"), Host: "admin.example.com"}

	answer = func(w http.ResponseWriter) {
		WriteLoginOutcome(w, auth.LoginResult{Session: auth.Session{Token: "s", UserID: "u", ExpiresAt: expires}, AccessToken: "a", AccessTokenExpiresAt: expires}, nil, true)
	}
	got, err := login(context.Background(), req)
	if err != nil || got.Session.Token != "s" || got.Session.UserID != "u" || !got.Session.ExpiresAt.Equal(expires) || got.AccessToken != "a" || !got.AccessTokenExpiresAt.Equal(expires) {
		t.Errorf("signed in: %+v, %v", got, err)
	}

	// Anything else reaches the person as auth said it.
	for _, refusal := range []error{auth.ErrInvalidCredentials, &auth.ErrTwoFactorRequired{PendingLoginToken: "pending"}, &auth.ErrTooManyAttempts{RetryAfter: time.Minute}} {
		want, again := httptest.NewRecorder(), httptest.NewRecorder()
		WriteLoginOutcome(want, auth.LoginResult{}, refusal, true)
		answer = func(w http.ResponseWriter) { WriteLoginOutcome(w, auth.LoginResult{}, refusal, true) }
		_, err := login(context.Background(), req)
		var passed *AuthAnswer
		if !errors.As(err, &passed) {
			t.Fatalf("%v: %v, want an AuthAnswer", refusal, err)
		}
		WriteLoginOutcome(again, auth.LoginResult{}, err, true)
		if again.Code != want.Code || again.Body.String() != want.Body.String() || again.Header().Get("Retry-After") != want.Header().Get("Retry-After") {
			t.Errorf("%v: answered %d %s, want %d %s", refusal, again.Code, again.Body, want.Code, want.Body)
		}
	}
}
