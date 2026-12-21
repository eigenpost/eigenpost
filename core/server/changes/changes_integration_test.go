//go:build integration

package changes_test

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/brand"
	"github.com/eigenpost/eigenpost/core/server/changes"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
	"github.com/eigenpost/eigenpost/core/server/secrets/secretstest"
	"github.com/eigenpost/eigenpost/core/server/settings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// freshDatabase returns a pool on a database of this test's own: announcements reach everyone on a
// database, and the services other packages test meanwhile announce too.
func freshDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	const env = "EIGENPOST_TEST_DATABASE_URL"
	own, err := url.Parse(os.Getenv(env))
	if err != nil {
		t.Fatal(err)
	}
	if own.String() == "" {
		return migrationstest.FreshSchemaPool(t) // skips the test
	}
	ctx := context.Background()
	server, err := pgx.Connect(ctx, own.String())
	if err != nil {
		t.Fatal(err)
	}
	own.Path = "/changes_test_" + strings.ToLower(rand.Text())
	name := pgx.Identifier{own.Path[1:]}.Sanitize()
	if _, err := server.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := server.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
		if err := server.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	t.Setenv(env, own.String())
	return migrationstest.FreshSchemaPool(t)
}

// service is one process on the shared database, with what it heard.
type service struct {
	notices *changes.Notices
	pool    *pgxpool.Pool
	heard   chan string
}

// startService starts one on db's schema, with a pool of its own.
func startService(t *testing.T, db *pgxpool.Pool, on func(*service)) *service {
	t.Helper()
	pool, err := pgxpool.NewWithConfig(context.Background(), db.Config())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	s := &service{notices: changes.New(pool, slog.New(slog.DiscardHandler)), pool: pool, heard: make(chan string, 100)}
	for _, topic := range []string{changes.Account, changes.User, changes.Choices, changes.Domains} {
		s.notices.On(topic, func(_ context.Context, id string) error {
			s.heard <- topic + " " + id
			return nil
		})
	}
	if on != nil {
		on(s)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); s.notices.Listen(ctx) }()
	t.Cleanup(func() { cancel(); <-stopped })
	// The domains are read once on connecting, so it hears from here on.
	s.expect(t, "domains ")
	return s
}

func (s *service) expect(t *testing.T, want string) {
	t.Helper()
	select {
	case got := <-s.heard:
		if got != want {
			t.Fatalf("heard %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("didn't hear %q", want)
	}
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never saw %s", what)
		}
	}
}

func TestAnnounce_Integration(t *testing.T) {
	db := freshDatabase(t)
	admin, webmail := startService(t, db, nil), startService(t, db, nil)
	ctx := context.Background()

	// The other hears it; the one that announced it has acted on it already.
	admin.notices.Announce(ctx, changes.Account, "account-1")
	webmail.expect(t, "account account-1")
	webmail.notices.Announce(ctx, changes.User, "user-1")
	admin.expect(t, "user user-1")
	admin.notices.Announce(ctx, changes.Choices, "user-1")
	webmail.expect(t, "choices user-1")

	// A request that has ended still has its change announced.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	admin.notices.Announce(gone, changes.Domains, "")
	webmail.expect(t, "domains ")
}

// A lost connection is made again, and what may have changed meanwhile read.
func TestListen_Integration_Reconnects(t *testing.T) {
	db := freshDatabase(t)
	webmail, admin := startService(t, db, nil), startService(t, db, nil)
	ctx := context.Background()
	if _, err := admin.pool.Exec(ctx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = current_database() AND query = 'LISTEN eigenpost_changes' AND pid <> pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	webmail.expect(t, "domains ")
	admin.expect(t, "domains ")
	admin.notices.Announce(ctx, changes.Account, "account-1")
	webmail.expect(t, "account account-1")
}

// A setting and a brand saved by one service are in force in the other.
func TestStores_Integration_HearEachOther(t *testing.T) {
	db := freshDatabase(t)
	ctx := context.Background()
	keys := secretstest.Keyring(t)

	type half struct {
		*service
		cfg      *config.Config
		settings *settings.Store
		brands   *brand.Store
	}
	start := func() half {
		cfg := &config.Config{}
		h := half{cfg: cfg, settings: settings.NewStore(cfg, keys, keys), brands: brand.NewStore(cfg)}
		h.service = startService(t, db, func(s *service) {
			if err := h.settings.Open(ctx, &settings.PostgresRows{Pool: s.pool}); err != nil {
				t.Fatal(err)
			}
			if err := h.brands.Open(ctx, &brand.PostgresRows{Pool: s.pool}); err != nil {
				t.Fatal(err)
			}
			s.notices.On(changes.Settings, func(ctx context.Context, _ string) error { return h.settings.Reload(ctx) })
			s.notices.On(changes.Brands, func(ctx context.Context, _ string) error { return h.brands.Reload(ctx) })
		})
		return h
	}
	admin, webmail := start(), start()

	const address = "https://changes.example.org"
	if _, err := admin.settings.Put(ctx, config.KeyWebmail, []byte(`{"url":"`+address+`"}`), ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the webmail address", func() bool { return webmail.cfg.Webmail() == address })

	id, err := admin.brands.Create(ctx, brand.Row{Name: "Changes test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.brands.Assign(ctx, id, nil, []string{"changes.example.org"}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the brand given to the domain", func() bool { return webmail.brands.Given()["changes.example.org"] != nil })
}
