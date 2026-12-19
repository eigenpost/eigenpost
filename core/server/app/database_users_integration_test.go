//go:build integration

package app

import (
	"context"
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/core/server/mailadmin/moxtest"
	"github.com/eigenpost/webmail/core/server/migrations/migrationstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// adminOnly are the tables the webmail has no access to at all.
var adminOnly = []string{"acme_accounts", "admin_activity", "dkim_keys", "import_folders", "import_mailboxes", "keyset_keys",
	"recovery_action_records", "setup_state", "version_mailed"}

// The webmail's database user reads the settings, brands and providers and can't change them, and sees
// nothing of the admin's own tables.
func TestDatabaseUsers_Integration(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	user := strings.ReplaceAll(moxtest.Unique("webmail"), "-", "_")
	address := func(password string) string {
		u, err := url.Parse(os.Getenv("EIGENPOST_TEST_DATABASE_URL"))
		if err != nil {
			t.Fatal(err)
		}
		u.User = url.UserPassword(user, password)
		return u.String()
	}
	t.Cleanup(func() {
		for _, sql := range []string{"DROP OWNED BY " + user, "DROP ROLE " + user} {
			if _, err := pool.Exec(ctx, sql); err != nil {
				t.Errorf("%s: %v", sql, err)
			}
		}
	})
	// Every run gives the password again, so it can be changed, quotes and all.
	for _, password := range []string{"first", `it's a "new" one\`} {
		if err := makeDatabaseUsers(ctx, conn.Conn(), address(password), ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := makeDatabaseUsers(ctx, conn.Conn(), os.Getenv("EIGENPOST_TEST_DATABASE_URL"), ""); err == nil {
		t.Error("the owner was taken for the webmail's user")
	}

	cfg, err := pgx.ParseConfig(address(`it's a "new" one\`))
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["search_path"] = pool.Config().ConnConfig.RuntimeParams["search_path"]
	webmail, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := webmail.Close(ctx); err != nil {
			t.Error(err)
		}
	}()
	allowed := func(sql string) bool {
		t.Helper()
		_, err := webmail.Exec(ctx, sql)
		var refusal *pgconn.PgError
		if errors.As(err, &refusal) && refusal.Code == "42501" {
			return false
		}
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return true
	}

	rows, err := pool.Query(ctx, `SELECT tablename::text FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		writes, reads := slices.Contains(webmailWrites, table), slices.Contains(webmailReads, table)
		if !writes && !reads && !slices.Contains(adminOnly, table) {
			t.Errorf("%s: decide what the webmail may do with it (webmailWrites, webmailReads, or adminOnly here)", table)
		}
		if got := allowed("SELECT FROM " + table + " LIMIT 1"); got != (writes || reads) {
			t.Errorf("the webmail reads %s: %v", table, got)
		}
		if got := allowed("DELETE FROM " + table + " WHERE false"); got != writes {
			t.Errorf("the webmail writes %s: %v", table, got)
		}
	}
	for _, table := range slices.Concat(webmailWrites, webmailReads, adminOnly) {
		if !slices.Contains(tables, table) {
			t.Errorf("%s is listed and isn't there", table)
		}
	}
	if allowed("CREATE TABLE mine (id INT)") {
		t.Error("the webmail makes tables")
	}
}
