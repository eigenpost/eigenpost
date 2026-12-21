//go:build integration

package api

// Integration test for the preferences routes over the real
// PostgresStore. Like core/server/auth's integration suite it needs a migrated
// PostgreSQL reachable via EIGENPOST_TEST_DATABASE_URL and skips without it.

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api/apitest"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPreferences_Integration_PatchThenGet(t *testing.T) {
	dbURL := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to run integration tests against a migrated PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("pool.Ping: %v", err)
	}
	store := auth.NewPostgresStore(pool)

	newUser := func(name string) auth.User {
		t.Helper()
		u, _, err := store.CreateUserWithPrimaryAccount(ctx, auth.MailAccount{
			IMAPHost:            "imap.example.com",
			IMAPPort:            993,
			IMAPTLSMode:         imap.TLSModeTLS,
			IMAPUsername:        fmt.Sprintf("%s-api-prefs-%d", name, time.Now().UnixNano()),
			IMAPSecretEncrypted: []byte{1},
		})
		if err != nil {
			t.Fatalf("CreateUserWithPrimaryAccount(%s): %v", name, err)
		}
		return u
	}
	alice := newUser("alice")
	bob := newUser("bob")

	enc, do := preferencesServer(t, store)
	aliceToken := apitest.AccessTokenFor(t, enc, alice.ID, "alice@example.com")
	bobToken := apitest.AccessTokenFor(t, enc, bob.ID, "bob@example.com")

	empty := do(aliceToken, http.MethodGet, "")
	apitest.WantStatus(t, empty, http.StatusOK)
	if doc, updatedAt := decodePreferencesReply(t, empty); doc != "{}" || updatedAt != nil {
		t.Fatalf("new user's GET = %s, want nothing saved", empty.Body.String())
	}

	patched := do(aliceToken, http.MethodPatch, `{"theme":"dark","listWidth":400,"future":{"x":1}}`)
	apitest.WantStatus(t, patched, http.StatusOK)
	patchedDoc, patchedAt := decodePreferencesReply(t, patched)

	got := do(aliceToken, http.MethodGet, "")
	apitest.WantStatus(t, got, http.StatusOK)
	gotDoc, gotAt := decodePreferencesReply(t, got)
	want := apitest.CanonicalJSON(t, `{"theme":"dark","listWidth":400,"future":{"x":1}}`)
	if patchedDoc != want || gotDoc != want {
		t.Fatalf("PATCH returned %s, next GET %s; want %s for both", patchedDoc, gotDoc, want)
	}
	if patchedAt == nil || gotAt == nil || *patchedAt != *gotAt {
		t.Fatalf("updatedAt: PATCH %v, GET %v; want the same time", patchedAt, gotAt)
	}
	if _, err := time.Parse(time.RFC3339, *gotAt); err != nil {
		t.Fatalf("updatedAt %q is not RFC 3339: %v", *gotAt, err)
	}

	other := do(bobToken, http.MethodGet, "")
	apitest.WantStatus(t, other, http.StatusOK)
	if doc, _ := decodePreferencesReply(t, other); doc != "{}" {
		t.Fatalf("bob sees %s, want nothing saved", doc)
	}
}
