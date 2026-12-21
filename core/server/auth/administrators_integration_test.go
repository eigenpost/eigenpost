//go:build integration

package auth

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
)

// Two administrators taking each other's role at once leave exactly one.
func TestPostgresStore_Integration_LastAdministrator(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	store := NewPostgresStore(pool)
	ctx := context.Background()
	alice := migrationstest.InsertUser(t, pool, "alice@example.org", true)
	bob := migrationstest.InsertUser(t, pool, "bob@example.org", true)

	for round := range 25 {
		if _, err := pool.Exec(ctx, `UPDATE users SET is_administrator = true`); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, id := range []string{alice, bob} {
			wg.Go(func() { errs[i] = store.SetAdministrator(ctx, id, false) })
		}
		wg.Wait()
		refused := 0
		for _, err := range errs {
			switch {
			case errors.Is(err, ErrLastAdministrator):
				refused++
			case err != nil:
				t.Fatalf("round %d: %v", round, err)
			}
		}
		n, err := store.CountAdministrators(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 || refused != 1 {
			t.Fatalf("round %d: %d administrators left, %d refused", round, n, refused)
		}
	}

	if err := store.SetAdministrator(ctx, "00000000-0000-0000-0000-000000000000", true); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown user: %v", err)
	}
	if err := store.SetAdministrator(ctx, "not-an-id", true); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("malformed id: %v", err)
	}
	users, err := store.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("users = %+v, %v", users, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO two_factor_credentials (user_id, totp_secret_encrypted) VALUES ($1, '\x01')`, bob); err != nil {
		t.Fatal(err)
	}
	users, err = store.ListUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range users {
		if u.TwoFactor != (u.ID == bob) || (u.ID == alice && u.Address != "alice@example.org") {
			t.Errorf("user = %+v", u)
		}
	}
}
