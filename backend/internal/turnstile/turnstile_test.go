package turnstile

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

const (
	realSecret = "0x4AAAAAAAexampleexampleexample"
	passSecret = "1x0000000000000000000000000000000AA"
)

// fakeSiteverify answers every check with answer and status, and records
// what it was sent.
type fakeSiteverify struct {
	status int
	answer string
	delay  time.Duration
	calls  atomic.Int32
	got    atomic.Pointer[verifyRequest]
}

func (f *fakeSiteverify) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		var req verifyRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("request body: %v", err)
		}
		f.got.Store(&req)
		if f.delay > 0 {
			select {
			case <-time.After(f.delay):
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.status)
		if _, err := w.Write([]byte(f.answer)); err != nil {
			t.Errorf("write answer: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

const good = `{"success":true,"action":"sign-in","hostname":"mail.example.com","error-codes":[]}`

func TestVerify(t *testing.T) {
	client := netip.MustParseAddr("192.0.2.7")
	for _, tc := range []struct {
		name    string
		secret  string
		status  int
		answer  string
		delay   time.Duration
		token   string
		action  string
		host    string
		want    error
		noCalls bool
	}{
		{name: "pass", status: 200, answer: good, host: "mail.example.com"},
		{name: "pass with a port and other case", status: 200, answer: good, host: "Mail.Example.com:8443"},
		{name: "refused", status: 200, answer: `{"success":false,"error-codes":["invalid-input-response"]}`, host: "mail.example.com", want: ErrRefused},
		{name: "spent token", status: 200, answer: `{"success":false,"error-codes":["timeout-or-duplicate"]}`, host: "mail.example.com", want: ErrRefused},
		{name: "wrong action", status: 200, answer: good, action: ActionForgotPassword, host: "mail.example.com", want: ErrRefused},
		{name: "wrong host", status: 200, answer: good, host: "mail.example.org", want: ErrRefused},
		{name: "test secret skips action and host", secret: passSecret, status: 200,
			answer: `{"success":true,"action":"","hostname":"example.com"}`, action: ActionForgotPassword, host: "mail.example.org"},
		{name: "test secret still needs success", secret: "2x0000000000000000000000000000000AA", status: 200,
			answer: `{"success":false,"error-codes":["invalid-input-response"]}`, host: "mail.example.com", want: ErrRefused},
		{name: "5xx fails open", status: 503, answer: `unavailable`, host: "mail.example.com"},
		{name: "timeout fails open", status: 200, answer: `{"success":false}`, delay: time.Second, host: "mail.example.com"},
		{name: "unreadable answer is refused", status: 200, answer: `<html>`, host: "mail.example.com", want: ErrRefused},
		{name: "4xx is refused", status: 400, answer: `{}`, host: "mail.example.com", want: ErrRefused},
		{name: "missing token", token: "-", host: "mail.example.com", want: ErrRefused, noCalls: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeSiteverify{status: tc.status, answer: tc.answer, delay: tc.delay}
			srv := fake.start(t)
			secret := tc.secret
			if secret == "" {
				secret = realSecret
			}
			timeout := Timeout
			if tc.delay > 0 {
				timeout = tc.delay / 10 // the answer comes too late
			}
			v := New("1x00000000000000000000AA", secret, WithURL(srv.URL), WithTimeout(timeout))
			token := "a-token"
			if tc.token == "-" {
				token = ""
			}
			action := tc.action
			if action == "" {
				action = ActionSignIn
			}
			err := v.Verify(context.Background(), token, action, client, tc.host)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("Verify = %v, want %v", err, tc.want)
			}
			if tc.noCalls {
				if n := fake.calls.Load(); n != 0 {
					t.Fatalf("Cloudflare was asked %d times", n)
				}
				return
			}
			got := fake.got.Load()
			if got == nil {
				t.Fatal("Cloudflare was not asked")
			}
			if got.Secret != secret || got.Response != token || got.RemoteIP != "192.0.2.7" {
				t.Errorf("sent %+v", *got)
			}
		})
	}
}

func TestVerifyUnreachableFailsOpen(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	v := New("1x00000000000000000000AA", realSecret, WithURL(url))
	if err := v.Verify(context.Background(), "a-token", ActionSignIn, netip.Addr{}, "mail.example.com"); err != nil {
		t.Fatalf("Verify = %v, want nil", err)
	}
}

func TestVerifyCallerGone(t *testing.T) {
	fake := &fakeSiteverify{status: 200, answer: good, delay: time.Second}
	srv := fake.start(t)
	v := New("1x00000000000000000000AA", realSecret, WithURL(srv.URL))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := v.Verify(ctx, "a-token", ActionSignIn, netip.Addr{}, "mail.example.com"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Verify = %v, want the caller's deadline", err)
	}
}

// A secret Cloudflare doesn't know is refused; one it knows passes, though
// the test token never does; no answer is unreachable.
func TestCheckSecret(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		answer string
		want   error
	}{
		{name: "known", status: 200, answer: `{"success":false,"error-codes":["invalid-input-response"]}`},
		{name: "test secret", status: 200, answer: `{"success":true}`},
		{name: "unknown", status: 200, answer: `{"success":false,"error-codes":["invalid-input-secret"]}`, want: ErrSecretRefused},
		{name: "outage", status: 503, answer: `{}`, want: ErrUnreachable},
	} {
		f := &fakeSiteverify{status: tc.status, answer: tc.answer}
		srv := f.start(t)
		if err := New("", realSecret, WithURL(srv.URL)).CheckSecret(context.Background()); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
		if got := f.got.Load(); got == nil || got.Secret != realSecret {
			t.Errorf("%s: sent %+v", tc.name, got)
		}
	}
}

// The live check follows its keys: off while either is missing or can't be
// read, the same verifier while they stay the same.
func TestLive(t *testing.T) {
	siteKey, secret, err := "", "", error(nil)
	l := NewLive(func() (string, string, error) { return siteKey, secret, err })
	if l.On() {
		t.Error("on without keys")
	}
	siteKey, secret = "1x00000000000000000000AA", passSecret
	first := l.Verifier()
	if first == nil || first.SiteKey() != siteKey || l.Verifier() != first {
		t.Fatalf("verifier = %+v", first)
	}
	siteKey = "0x4AAAAAAAother"
	if v := l.Verifier(); v == first || v.SiteKey() != siteKey {
		t.Errorf("a new site key kept %+v", v)
	}
	err = errors.New("sealed secret unreadable")
	if l.On() {
		t.Error("on with an unreadable secret")
	}
}
