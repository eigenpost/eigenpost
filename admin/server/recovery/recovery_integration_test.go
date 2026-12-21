//go:build integration

package recovery

import (
	"context"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
)

func TestLog_Integration(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	log := NewLog(pool)
	ctx := context.Background()
	admin := migrationstest.InsertUser(t, pool, "admin@example.org", true)
	alice := migrationstest.InsertUser(t, pool, "alice@example.org", false)

	if records, err := log.List(ctx); err != nil || len(records) != 0 {
		t.Fatalf("empty trail = %+v, %v", records, err)
	}
	if err := log.Add(ctx, Record{AdministratorUserID: admin, AffectedUserID: alice, Action: ActionDisableTwoFactor}); err != nil {
		t.Fatal(err)
	}
	records, err := log.List(ctx)
	if err != nil || len(records) != 1 {
		t.Fatalf("trail = %+v, %v", records, err)
	}
	r := records[0]
	if r.ID == "" || r.CreatedAt.IsZero() || r.AdministratorUserID != admin || r.AffectedUserID != alice || r.Action != ActionDisableTwoFactor {
		t.Errorf("record = %+v", r)
	}
}
