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

	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// adminOnly are the tables neither auth nor the webmail has any access to.
var adminOnly = []string{"acme_accounts", "admin_activity", "dkim_keys", "import_folders", "import_mailboxes", "keyset_keys",
	"recovery_action_records", "session_handoffs", "setup_state", "version_mailed"}

// Each service's database user reads and writes what it is listed with, and nothing else.
func TestDatabaseUsers_Integration(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	ctx := context.Background()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	address := func(user, password string) string {
		u, err := url.Parse(os.Getenv("EIGENPOST_TEST_DATABASE_URL"))
		if err != nil {
			t.Fatal(err)
		}
		u.User = url.UserPassword(user, password)
		return u.String()
	}
	name := func(service string) string {
		user := strings.ReplaceAll(moxtest.Unique(service), "-", "_")
		t.Cleanup(func() {
			for _, sql := range []string{"DROP OWNED BY " + user, "DROP ROLE " + user} {
				if _, err := pool.Exec(ctx, sql); err != nil {
					t.Errorf("%s: %v", sql, err)
				}
			}
		})
		return user
	}
	auth, webmail, admin := name("auth"), name("webmail"), name("admin")
	// Every run gives the password again, so it can be changed, quotes and all.
	const last = `it's a "new" one\`
	for _, password := range []string{"first", last} {
		if err := makeDatabaseUsers(ctx, conn.Conn(), databaseURLs{address(auth, password), address(webmail, password), address(admin, password)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := makeDatabaseUsers(ctx, conn.Conn(), databaseURLs{webmail: os.Getenv("EIGENPOST_TEST_DATABASE_URL")}); err == nil {
		t.Error("the owner was taken for the webmail's user")
	}

	rows, err := pool.Query(ctx, `SELECT tablename::text FROM pg_tables WHERE schemaname = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	listed := slices.Concat(authWrites, authReads, webmailWrites, webmailReads, adminOnly)
	for _, table := range tables {
		if !slices.Contains(listed, table) {
			t.Errorf("%s: decide which services may use it (database_users.go, or adminOnly here)", table)
		}
	}
	for _, table := range listed {
		if !slices.Contains(tables, table) {
			t.Errorf("%s is listed and isn't there", table)
		}
	}

	for _, service := range []struct {
		user          string
		writes, reads func(table string) bool
	}{
		{auth, func(table string) bool { return slices.Contains(authWrites, table) }, func(table string) bool { return slices.Contains(authReads, table) }},
		{webmail, func(table string) bool { return slices.Contains(webmailWrites, table) || table == "sessions" }, func(table string) bool {
			return slices.Contains(webmailReads, table) || webmailPart[table] != ""
		}},
		{admin, func(table string) bool { return !slices.Contains(adminReads, table) }, func(table string) bool { return slices.Contains(adminReads, table) }},
	} {
		cfg, err := pgx.ParseConfig(address(service.user, last))
		if err != nil {
			t.Fatal(err)
		}
		cfg.RuntimeParams["search_path"] = pool.Config().ConnConfig.RuntimeParams["search_path"]
		as, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		allowed := func(sql string) bool {
			t.Helper()
			_, err := as.Exec(ctx, sql)
			var refusal *pgconn.PgError
			if errors.As(err, &refusal) && refusal.Code == "42501" {
				return false
			}
			if err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
			return true
		}
		for _, table := range tables {
			writes, reads := service.writes(table), service.reads(table)
			if got := allowed("SELECT FROM " + table + " LIMIT 1"); got != (writes || reads) {
				t.Errorf("%s reads %s: %v", service.user, table, got)
			}
			if got := allowed("DELETE FROM " + table + " WHERE false"); got != writes {
				t.Errorf("%s writes %s: %v", service.user, table, got)
			}
		}
		// A taken-over webmail can't make itself someone else, an administrator least of all.
		if service.user == webmail {
			for _, sql := range []string{
				"UPDATE users SET is_administrator = true WHERE false",
				"UPDATE users SET sign_in_address = NULL WHERE false",
				"UPDATE users SET primary_account_id = NULL WHERE false",
				"INSERT INTO users DEFAULT VALUES",
				"INSERT INTO sessions (token_hash, user_id, expires_at) SELECT '', id, now() FROM users WHERE false",
				"UPDATE sessions SET user_id = user_id WHERE false",
				"UPDATE sessions SET app = 'admin' WHERE false",
				"UPDATE mail_accounts SET owner_user_id = owner_user_id WHERE false",
				"UPDATE mail_accounts SET imap_host = '' WHERE false",
				"UPDATE mail_accounts SET imap_username = '' WHERE false",
				"UPDATE mail_accounts SET is_primary = true WHERE false",
			} {
				if allowed(sql) {
					t.Errorf("the webmail may: %s", sql)
				}
			}
			for _, sql := range []string{
				"SELECT 1 FROM users WHERE false FOR UPDATE",
				"UPDATE sessions SET last_active_at = now(), last_address = '' WHERE false",
				"UPDATE mail_accounts SET credential_status = 'ok', updated_at = now() WHERE false",
			} {
				if !allowed(sql) {
					t.Errorf("the webmail may not: %s", sql)
				}
			}
		}
		if allowed("CREATE TABLE mine (id INT)") {
			t.Errorf("%s makes tables", service.user)
		}
		if err := as.Close(ctx); err != nil {
			t.Error(err)
		}
	}
}
