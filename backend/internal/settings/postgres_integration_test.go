//go:build integration

package settings

import (
	"context"
	"os"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Every key the store writes, with a sealed secret where it keeps one, is taken by the table's checks: a key
// added in code but not in a migration made every save of it fail.
func TestPostgresRows_Integration_EveryKey(t *testing.T) {
	url := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("EIGENPOST_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	rows := &PostgresRows{Pool: pool}

	// The database is shared with other tests: put back what was there.
	before, err := rows.ListSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range append(append([]string{}, Keys...), config.KeyDNS) {
			if _, err := rows.DeleteSetting(context.Background(), key); err != nil {
				t.Error(err)
			}
		}
		for _, row := range before {
			if err := rows.PutSetting(context.Background(), row); err != nil {
				t.Error(err)
			}
		}
	})

	sealed := map[string]bool{config.KeySystemMail: true, config.KeyDNS: true, config.KeyHumanCheck: true}
	for _, key := range append(append([]string{}, Keys...), config.KeyDNS) {
		row := Row{Key: key, Value: []byte(`{}`)}
		if sealed[key] {
			row.Sealed = []byte("sealed")
		}
		if err := rows.PutSetting(ctx, row); err != nil {
			t.Errorf("saving %s: %v", key, err)
		}
	}
}
