package webmailapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/api/apitest"
)

// fakeAccountMetadata is one account's METADATA entries on mailbox "".
type fakeAccountMetadata struct {
	mu        sync.Mutex
	available bool
	entries   map[string][]byte
	gets      int
	sets      int
	closes    int
}

func (f *fakeAccountMetadata) MetadataAvailable(context.Context) (bool, error) {
	return f.available, nil
}

func (f *fakeAccountMetadata) GetMetadata(_ context.Context, entry string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	v, ok := f.entries[entry]
	return v, ok, nil
}

func (f *fakeAccountMetadata) SetMetadata(_ context.Context, entry string, value []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets++
	if value == nil {
		delete(f.entries, entry)
	} else {
		f.entries[entry] = value
	}
	return nil
}

func (f *fakeAccountMetadata) Close(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closes++
	return nil
}

func (f *fakeAccountMetadata) entry() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.entries[TrustedSendersEntry])
}

// onMailServer opens md for user-1 only, as for a primary account on the
// bundled server; every other user's list stays in the store.
func onMailServer(md *fakeAccountMetadata) OpenAccountMetadata {
	return func(_ context.Context, userID string) (AccountMetadata, error) {
		if userID != "user-1" {
			return nil, nil
		}
		return md, nil
	}
}

func TestMailServerTrustedSenders_OnServer(t *testing.T) {
	t.Parallel()
	md := &fakeAccountMetadata{available: true, entries: map[string][]byte{
		// Written by another client: mixed case, CRLF, a repeat, unsorted.
		TrustedSendersEntry: []byte("Carol@Example.org\r\nbob@example.com\r\ncarol@example.org\r\n"),
	}}
	db := newMemTrustedSenders()
	enc, do := trustedSendersServer(t, NewMailServerTrustedSenders(db, onMailServer(md), nil), api.AccessCheck{})
	token := apitest.AccessTokenFor(t, enc, "user-1", "alice@example.com")

	rec := do(token, http.MethodGet, "/api/v1/trusted-senders", "")
	apitest.WantStatus(t, rec, http.StatusOK)
	if got := strings.TrimSpace(rec.Body.String()); got != `{"senders":[{"address":"bob@example.com"},{"address":"carol@example.org"}]}` {
		t.Fatalf("list = %s", got)
	}

	apitest.WantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"Alice@Example.net"}`), http.StatusNoContent)
	if got, want := md.entry(), "alice@example.net\nbob@example.com\ncarol@example.org"; got != want {
		t.Fatalf("entry = %q, want %q", got, want)
	}
	setsBefore := md.sets
	apitest.WantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"alice@example.net"}`), http.StatusNoContent)
	apitest.WantStatus(t, do(token, http.MethodDelete, "/api/v1/trusted-senders/dave@example.com", ""), http.StatusNoContent)
	if md.sets != setsBefore {
		t.Errorf("unchanged list written %d times", md.sets-setsBefore)
	}

	for _, a := range []string{"alice@example.net", "bob@example.com", "carol@example.org"} {
		apitest.WantStatus(t, do(token, http.MethodDelete, "/api/v1/trusted-senders/"+a, ""), http.StatusNoContent)
	}
	if _, ok := md.entries[TrustedSendersEntry]; ok {
		t.Errorf("empty list left entry %q, want it removed", md.entry())
	}
	if got, _ := db.ListTrustedSenders(context.Background(), "user-1"); len(got) != 0 {
		t.Errorf("store holds %v for a user on the mail server", got)
	}
	if md.closes != md.gets {
		t.Errorf("%d sessions closed for %d reads", md.closes, md.gets)
	}
}

func TestMailServerTrustedSenders_ReadOnceThenCached(t *testing.T) {
	t.Parallel()
	md := &fakeAccountMetadata{available: true, entries: map[string][]byte{TrustedSendersEntry: []byte("bob@example.com")}}
	s := NewMailServerTrustedSenders(newMemTrustedSenders(), onMailServer(md), nil)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	ctx := context.Background()

	list := func() string {
		t.Helper()
		got, err := s.ListTrustedSenders(ctx, "user-1")
		if err != nil {
			t.Fatalf("ListTrustedSenders: %v", err)
		}
		out := []string{}
		for _, g := range got {
			out = append(out, g.Address)
		}
		return strings.Join(out, ",")
	}

	list()
	list()
	if md.gets != 1 {
		t.Fatalf("two lists read the server %d times, want 1", md.gets)
	}
	// Another install adds carol; a change here reads afresh and keeps it.
	md.entries[TrustedSendersEntry] = []byte("bob@example.com\ncarol@example.org")
	if err := s.AddTrustedSender(ctx, "user-1", "alice@example.net"); err != nil {
		t.Fatalf("AddTrustedSender: %v", err)
	}
	if got := list(); got != "alice@example.net,bob@example.com,carol@example.org" {
		t.Fatalf("after add = %s", got)
	}
	md.entries[TrustedSendersEntry] = []byte("dave@example.com")
	if got := list(); got != "alice@example.net,bob@example.com,carol@example.org" {
		t.Fatalf("within the cache time = %s, want the kept list", got)
	}
	now = now.Add(trustedSendersKept)
	if got := list(); got != "dave@example.com" {
		t.Fatalf("after the cache time = %s, want the server's", got)
	}
}

func TestMailServerTrustedSenders_TooMany(t *testing.T) {
	t.Parallel()
	full := make([]string, MaxTrustedSenders)
	for i := range full {
		full[i] = fmt.Sprintf("user%04d@example.com", i)
	}
	md := &fakeAccountMetadata{available: true, entries: map[string][]byte{TrustedSendersEntry: []byte(strings.Join(full, "\n"))}}
	enc, do := trustedSendersServer(t, NewMailServerTrustedSenders(newMemTrustedSenders(), onMailServer(md), nil), api.AccessCheck{})
	token := apitest.AccessTokenFor(t, enc, "user-1", "alice@example.com")

	rec := do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"bob@example.org"}`)
	apitest.WantStatus(t, rec, http.StatusBadRequest)
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e.Error != "too_many" {
		t.Fatalf("body = %s, want error too_many", rec.Body.String())
	}
	// One already there is still fine, and nothing was written.
	apitest.WantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"user0000@example.com"}`), http.StatusNoContent)
	if md.sets != 0 {
		t.Errorf("full list written %d times", md.sets)
	}
}

// Other servers, and Eigenpost's own without METADATA, keep the store.
func TestMailServerTrustedSenders_ElsewhereInStore(t *testing.T) {
	t.Parallel()
	for name, open := range map[string]OpenAccountMetadata{
		"not on the bundled server": onMailServer(&fakeAccountMetadata{available: true, entries: map[string][]byte{}}),
		"no METADATA": func(context.Context, string) (AccountMetadata, error) {
			return &fakeAccountMetadata{entries: map[string][]byte{}}, nil
		},
		"no opener": nil,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := newMemTrustedSenders()
			enc, do := trustedSendersServer(t, NewMailServerTrustedSenders(db, open, nil), api.AccessCheck{})
			token := apitest.AccessTokenFor(t, enc, "user-2", "bob@example.org")
			apitest.WantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"alice@example.com"}`), http.StatusNoContent)
			if got := listTrusted(t, do, token); strings.Join(got, ",") != "alice@example.com" {
				t.Fatalf("list = %v", got)
			}
			apitest.WantStatus(t, do(token, http.MethodDelete, "/api/v1/trusted-senders/alice@example.com", ""), http.StatusNoContent)
			if got, _ := db.ListTrustedSenders(context.Background(), "user-2"); len(got) != 0 {
				t.Fatalf("store after delete = %v", got)
			}
		})
	}
}

// A mail server that can't be reached is an error, never a quiet switch to
// the store.
func TestMailServerTrustedSenders_OpenFails(t *testing.T) {
	t.Parallel()
	db := newMemTrustedSenders()
	open := func(context.Context, string) (AccountMetadata, error) { return nil, errors.New("imap down") }
	enc, do := trustedSendersServer(t, NewMailServerTrustedSenders(db, open, nil), api.AccessCheck{})
	token := apitest.AccessTokenFor(t, enc, "user-1", "alice@example.com")
	apitest.WantStatus(t, do(token, http.MethodPost, "/api/v1/trusted-senders", `{"address":"bob@example.org"}`), http.StatusInternalServerError)
	if got, _ := db.ListTrustedSenders(context.Background(), "user-1"); len(got) != 0 {
		t.Fatalf("store holds %v", got)
	}
}

// fakeDataMoves is data_moves in memory.
type fakeDataMoves struct {
	mu    sync.Mutex
	moves map[string]int // by user and kind
}

func (f *fakeDataMoves) Moved(_ context.Context, userID, kind string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.moves[userID+"/"+kind]
	return ok, nil
}

func (f *fakeDataMoves) RecordMove(_ context.Context, userID, kind string, count int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.moves[userID+"/"+kind]; !ok {
		f.moves[userID+"/"+kind] = count
	}
	return nil
}

func TestMailServerTrustedSenders_MovesStoreListFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	md := &fakeAccountMetadata{available: true, entries: map[string][]byte{
		TrustedSendersEntry: []byte("bob@example.com"),
	}}
	db := newMemTrustedSenders()
	for _, a := range []string{"carol@example.org", "bob@example.com"} {
		if err := db.AddTrustedSender(ctx, "user-1", a); err != nil {
			t.Fatal(err)
		}
	}
	moves := &fakeDataMoves{moves: map[string]int{}}
	s := NewMailServerTrustedSenders(db, onMailServer(md), moves)

	// The first read finds the store's list on the mail server.
	list, err := s.ListTrustedSenders(ctx, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(list); got != "[{bob@example.com 0001-01-01 00:00:00 +0000 UTC} {carol@example.org 0001-01-01 00:00:00 +0000 UTC}]" {
		t.Fatalf("list = %s", got)
	}
	if got := md.entry(); got != "bob@example.com\ncarol@example.org" {
		t.Fatalf("entry = %q", got)
	}
	if moves.moves["user-1/"+TrustedSendersMoved] != 2 {
		t.Fatalf("moves = %v, want a count of 2", moves.moves)
	}

	// Moved once: a removal stays removed, and the store keeps its rows.
	if err := s.RemoveTrustedSender(ctx, "user-1", "carol@example.org"); err != nil {
		t.Fatal(err)
	}
	if count, moved, err := s.MoveTrustedSenders(ctx, "user-1"); err != nil || moved || count != 0 {
		t.Fatalf("MoveTrustedSenders = %d, %v, %v; want nothing moved", count, moved, err)
	}
	fresh := NewMailServerTrustedSenders(db, onMailServer(md), moves)
	if count, moved, err := fresh.MoveTrustedSenders(ctx, "user-1"); err != nil || moved || count != 0 {
		t.Fatalf("a new instance's MoveTrustedSenders = %d, %v, %v; want nothing moved", count, moved, err)
	}
	if got := md.entry(); got != "bob@example.com" {
		t.Fatalf("entry = %q after removing carol", got)
	}
	if stored, _ := db.ListTrustedSenders(ctx, "user-1"); len(stored) != 2 {
		t.Fatalf("store holds %d, want its 2 rows kept", len(stored))
	}

	// A User whose list isn't on a mail server is never moved.
	if _, moved, err := s.MoveTrustedSenders(ctx, "user-2"); err != nil || moved {
		t.Fatalf("user-2 moved = %v, %v", moved, err)
	}
}
