package identity

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// scheduledService answers the scheduled/* calls as the contract
// (specs 069, mox-scheduled.md) has them, for alice's token only.
func scheduledService(t *testing.T) *Client {
	t.Helper()
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if _, err := w.Write([]byte(body)); err != nil {
			t.Errorf("writing: %v", err)
		}
	}
	check := func(w http.ResponseWriter, r *http.Request) bool {
		if id, secret, ok := r.BasicAuth(); !ok || id != testClientID || secret != testSecret {
			answer(w, http.StatusUnauthorized, `{"error":"invalid_client"}`)
			return false
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("form: %v", err)
		}
		switch r.PostForm.Get("access_token") {
		case "jwt.alice":
			return true
		case "jwt.setup":
			answer(w, http.StatusForbidden, `{"error":"setup_required"}`)
		default:
			answer(w, http.StatusUnauthorized, `{"error":"invalid_token"}`)
		}
		return false
	}
	mux.HandleFunc("POST /identity/scheduled/list", func(w http.ResponseWriter, r *http.Request) {
		if check(w, r) {
			answer(w, http.StatusOK, `{"messages":[{"id":41,"sendAt":"2026-12-20T08:00:00Z","recipients":2,"state":"held","messageId":"<a1b2@example.org>"},{"id":42,"sendAt":"2026-12-14T08:00:00Z","recipients":1,"state":"sending"}]}`)
		}
	})
	act := func(w http.ResponseWriter, r *http.Request) {
		if !check(w, r) {
			return
		}
		switch r.PostForm.Get("id") {
		case "41":
			w.WriteHeader(http.StatusNoContent)
		case "42":
			answer(w, http.StatusConflict, `{"error":"sending"}`)
		default:
			answer(w, http.StatusNotFound, `{"error":"not_found"}`)
		}
	}
	mux.HandleFunc("POST /identity/scheduled/cancel", act)
	mux.HandleFunc("POST /identity/scheduled/release", act)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestScheduledCalls(t *testing.T) {
	c := scheduledService(t)
	ctx := context.Background()

	list, err := c.ListScheduled(ctx, "jwt.alice")
	if err != nil {
		t.Fatalf("ListScheduled: %v", err)
	}
	want := []Queued{
		{ID: 41, SendAt: time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC), Recipients: 2, MessageID: "<a1b2@example.org>"},
		{ID: 42, SendAt: time.Date(2026, 12, 14, 8, 0, 0, 0, time.UTC), Recipients: 1, Sending: true},
	}
	if len(list) != len(want) {
		t.Fatalf("list = %+v, want %+v", list, want)
	}
	for i := range want {
		if list[i].ID != want[i].ID || !list[i].SendAt.Equal(want[i].SendAt) || list[i].Recipients != want[i].Recipients || list[i].Sending != want[i].Sending || list[i].MessageID != want[i].MessageID {
			t.Errorf("list[%d] = %+v, want %+v", i, list[i], want[i])
		}
	}

	if err := c.CancelScheduled(ctx, "jwt.alice", 41); err != nil {
		t.Errorf("cancel: %v", err)
	}
	if err := c.CancelScheduled(ctx, "jwt.alice", 42); !errors.Is(err, ErrSending) {
		t.Errorf("cancel while sending: err = %v, want ErrSending", err)
	}
	if err := c.CancelScheduled(ctx, "jwt.alice", 7); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancel unknown: err = %v, want ErrNotFound", err)
	}
	if err := c.ReleaseScheduled(ctx, "jwt.alice", 41); err != nil {
		t.Errorf("release: %v", err)
	}
	if err := c.ReleaseScheduled(ctx, "jwt.alice", 7); !errors.Is(err, ErrNotFound) {
		t.Errorf("release unknown: err = %v, want ErrNotFound", err)
	}
	if _, err := c.ListScheduled(ctx, "jwt.other"); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("refused token: err = %v, want ErrInvalidToken", err)
	}
	if _, err := c.ListScheduled(ctx, "jwt.setup"); !errors.Is(err, ErrSetupRequired) {
		t.Errorf("setup token: err = %v, want ErrSetupRequired", err)
	}
}

func TestScheduledListUnknownState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := w.Write([]byte(`{"messages":[{"id":41,"sendAt":"2026-12-20T08:00:00Z","recipients":1,"state":"delivered"}]}`)); err != nil {
			t.Errorf("writing: %v", err)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL+"/identity/", testClientID, testSecret, WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListScheduled(context.Background(), "jwt.alice"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}
