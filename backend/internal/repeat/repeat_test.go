package repeat_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/repeat"
)

// failingFirst answers status to the first request and 207 with the body it got after that.
func failingFirst(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(status)
			return
		}
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestReads(t *testing.T) {
	t.Parallel()
	client := &http.Client{Transport: repeat.Reads(nil)}
	cases := []struct {
		name     string
		method   string
		status   int
		wantHits int32
		want     int
	}{
		{"a read after a 503 is sent again", "PROPFIND", http.StatusServiceUnavailable, 2, http.StatusMultiStatus},
		{"a read after a 504 is sent again", http.MethodGet, http.StatusGatewayTimeout, 2, http.StatusMultiStatus},
		{"a write after a 503 is not", http.MethodPut, http.StatusServiceUnavailable, 1, http.StatusServiceUnavailable},
		{"a read refused for good is not", http.MethodGet, http.StatusNotFound, 1, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, hits := failingFirst(t, tc.status)
			req, err := http.NewRequest(tc.method, srv.URL, strings.NewReader("<propfind/>"))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tc.want || hits.Load() != tc.wantHits {
				t.Fatalf("status %d after %d requests, want %d after %d", resp.StatusCode, hits.Load(), tc.want, tc.wantHits)
			}
			if tc.want == http.StatusMultiStatus && string(body) != "<propfind/>" {
				t.Errorf("second try sent %q, want the same body", body)
			}
		})
	}
}

// Only one more try: a server still failing answers with its failure.
func TestReadsOnce(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	resp, err := (&http.Client{Transport: repeat.Reads(nil)}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || hits.Load() != 2 {
		t.Fatalf("status %d after %d requests, want 502 after 2", resp.StatusCode, hits.Load())
	}
}

// A caller that gave up isn't kept waiting for a second try.
func TestReadsNotAfterCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		cancel()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&http.Client{Transport: repeat.Reads(nil)}).Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	if hits.Load() != 1 {
		t.Fatalf("%d requests after cancel, want 1", hits.Load())
	}
}

// A server that refuses the connection, as one restarting does, is asked once more; the second
// try finds it up.
func TestReadsAfterRefusedConnection(t *testing.T) {
	t.Parallel()
	var tries atomic.Int32
	base := roundTripper(func(req *http.Request) (*http.Response, error) {
		if tries.Add(1) == 1 {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody, Request: req}, nil
	})
	resp, err := (&http.Client{Transport: repeat.Reads(base)}).Get("http://calendar.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if tries.Load() != 2 {
		t.Fatalf("%d tries, want 2", tries.Load())
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
