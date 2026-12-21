package release

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestNewer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		running, tag string
		want         bool
	}{
		{"0.16.0", "v0.17.0", true},
		{"0.16.0", "0.16.1", true},
		{"0.9.0", "v0.10.0", true},
		{"0.16.0", "v1.0.0", true},
		{"0.17.0", "v0.17.0", false},
		{"0.17.1", "v0.17.0", false},
		{"0.17.0-rc.1", "v0.17.0", false},
		{"0.16.0", "latest", false},
	}
	for _, tc := range cases {
		running, _ := parse(tc.running)
		got, ok := parse(tc.tag)
		if (ok && newer(got, running)) != tc.want {
			t.Errorf("running %s, latest %s: available %v, want %v", tc.running, tc.tag, !tc.want, tc.want)
		}
	}
	if _, ok := parse(""); ok {
		t.Error(`"" parses as a version`)
	}
}

type memMailed struct{ version string }

func (m *memMailed) MailedVersion(context.Context) (string, error) { return m.version, nil }
func (m *memMailed) SetMailedVersion(_ context.Context, v string) error {
	m.version = v
	return nil
}

// github answers tag as the latest release and counts the requests.
func github(t *testing.T, tag string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get("User-Agent") != "Eigenpost" {
			t.Errorf("User-Agent %q", r.Header.Get("User-Agent"))
		}
		_, _ = io.WriteString(w, `{"tag_name":"`+tag+`","html_url":"https://github.com/eigenpost/eigenpost/releases/tag/`+tag+`"}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func checker(srv *httptest.Server, running string, on *atomic.Bool, mailed *memMailed, mails *atomic.Int32) *Checker {
	return &Checker{
		Running: running,
		On:      on.Load,
		Mail: func(context.Context, Release) error {
			mails.Add(1)
			return nil
		},
		Mailed: mailed,
		Logger: slog.New(slog.DiscardHandler),
		url:    srv.URL,
		client: srv.Client(),
	}
}

func TestCheckMailsOncePerVersion(t *testing.T) {
	t.Parallel()
	srv, _ := github(t, "v0.17.0")
	var on atomic.Bool
	on.Store(true)
	var mails atomic.Int32
	mailed := &memMailed{}
	c := checker(srv, "0.16.0", &on, mailed, &mails)
	c.Check(context.Background())
	if rel, ok := c.Available(); !ok || rel.Version != "0.17.0" || rel.URL != "https://github.com/eigenpost/eigenpost/releases/tag/v0.17.0" {
		t.Fatalf("Available() = %+v, %v", rel, ok)
	}
	c.Check(context.Background())
	// A restart: a new checker over the same store.
	checker(srv, "0.16.0", &on, mailed, &mails).Check(context.Background())
	if mails.Load() != 1 || mailed.version != "0.17.0" {
		t.Errorf("%d mails, mailed %q; want 1 about 0.17.0", mails.Load(), mailed.version)
	}

	// Once the server runs it, there is nothing to say.
	up := checker(srv, "0.17.0", &on, mailed, &mails)
	up.Check(context.Background())
	if _, ok := up.Available(); ok {
		t.Error("the running version is said to be available")
	}
}

func TestCheckOffAsksNothing(t *testing.T) {
	t.Parallel()
	srv, hits := github(t, "v0.17.0")
	var on atomic.Bool
	on.Store(true)
	var mails atomic.Int32
	c := checker(srv, "0.16.0", &on, &memMailed{}, &mails)
	c.Check(context.Background())
	on.Store(false)
	if _, ok := c.Available(); ok {
		t.Error("a release is said to be available with the check off")
	}
	c.Check(context.Background())
	if hits.Load() != 1 {
		t.Errorf("%d requests, want only the one made while on", hits.Load())
	}
}
