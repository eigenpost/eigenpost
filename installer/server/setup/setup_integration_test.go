//go:build integration

package setup

// Setup's state against a real PostgreSQL, each test on a schema of its own
// (migrationstest.FreshSchemaPool).

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
	"github.com/jackc/pgx/v5/pgxpool"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func newUser(t *testing.T, pool *pgxpool.Pool, address string) string {
	t.Helper()
	u, _, err := auth.NewPostgresStore(pool).CreateUserWithPrimaryAccount(context.Background(), auth.MailAccount{
		IMAPHost: "imap.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: address,
		IMAPSecretEncrypted: []byte("sealed"),
	})
	if err != nil {
		t.Fatalf("create %s: %v", address, err)
	}
	// As signing in keeps it.
	if _, err := pool.Exec(context.Background(), `UPDATE users SET sign_in_address = $2 WHERE id = $1`, u.ID, address); err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// Two setups claiming the first administrator at once, through the database:
// one wins, the other is told setup is past that.
func TestSetup_Integration_Claim(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	ctx := context.Background()
	store := &PostgresStore{Pool: pool}
	s, err := Start(ctx, store, t.TempDir(), quiet)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Needed() {
		t.Fatal("a fresh database has no setup")
	}
	st, ok, err := store.Load(ctx)
	if err != nil || !ok || st.Step != StepCode || len(st.CodeHash) != 32 {
		t.Fatalf("state = %+v, %v, %v", st, ok, err)
	}
	if moved, err := store.Advance(ctx, []string{StepCode, StepServer}, StepAdministrator, ServerBundled); err != nil || !moved {
		t.Fatalf("advance = %v, %v", moved, err)
	}

	ids := []string{newUser(t, pool, "alice@example.org"), newUser(t, pool, "bob@example.org"), newUser(t, pool, "carol@example.org")}
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = store.Claim(ctx, id)
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrDone):
			t.Errorf("claim: %v", err)
		}
	}
	var admins int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE is_administrator`).Scan(&admins); err != nil {
		t.Fatal(err)
	}
	if won != 1 || admins != 1 {
		t.Fatalf("%d claims won, %d administrators", won, admins)
	}
	if st, _, err := store.Load(ctx); err != nil || st.Step != StepPurpose || st.Server != ServerBundled {
		t.Fatalf("state = %+v, %v", st, err)
	}
	if address, err := store.Administrator(ctx); err != nil || !slices.Contains([]string{"alice@example.org", "bob@example.org", "carol@example.org"}, address) {
		t.Fatalf("the administrator is %q, %v", address, err)
	}
	if err := store.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _, err := store.Load(ctx); err != nil || st.Step != StepDone || st.CodeHash != nil {
		t.Fatalf("finished = %+v, %v", st, err)
	}
}

// An install that has people when this version first starts never shows
func TestSetup_Integration_ExistingInstall(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	newUser(t, pool, "alice@example.org")
	s, err := Start(context.Background(), &PostgresStore{Pool: pool}, t.TempDir(), quiet)
	if err != nil {
		t.Fatal(err)
	}
	if s.Needed() {
		t.Fatal("an existing install shows setup")
	}
	st, err := s.State(context.Background())
	if err != nil || st.Step != StepDone {
		t.Fatalf("state = %+v, %v", st, err)
	}
}
