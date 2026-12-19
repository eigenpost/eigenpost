package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
)

// The services' own users of the database, each as the address the service has in
// EIGENPOST_DATABASE_URL. `migrate`, which has the owner's, makes them; without
// them every service is the owner.
const (
	AuthDatabaseURLEnv    = "EIGENPOST_AUTH_DATABASE_URL"
	WebmailDatabaseURLEnv = "EIGENPOST_WEBMAIL_DATABASE_URL"
	AdminDatabaseURLEnv   = "EIGENPOST_ADMIN_DATABASE_URL"
)

// What auth and the webmail may do with each table. One a service has in
// neither list is closed to it, as every new table is until it is listed.
var (
	authWrites = []string{
		"access_token_key", "account_links", "mail_accounts", "recovery_addresses", "sessions", "sign_ins",
		"two_factor_credentials", "two_factor_recovery_codes", "user_preferences", "users",
	}
	authReads = []string{"brand_assignments", "brands", "domain_checks", "operator_settings", "provider_settings", "signatures", "webmail_mail_key"}

	webmailWrites = []string{
		"account_links", "assistant_activity", "assistant_connection_accounts", "assistant_connections", "assistant_drafts",
		"calendar_links", "calendar_subscriptions", "contacts", "data_moves", "device_setup_links", "domain_checks",
		"import_contacts", "mail_accounts", "oauth_clients", "push_devices", "push_folder_state", "push_keys",
		"push_reauth_notices", "recovery_addresses", "scheduled_sends", "session_handoffs", "sessions", "sign_ins",
		"signatures", "trusted_senders", "two_factor_credentials", "two_factor_recovery_codes", "user_preferences", "users",
	}
	webmailReads = []string{"access_token_key", "brand_assignments", "brands", "operator_settings", "provider_settings", "webmail_mail_key"}

	// adminReads are the only tables the admin can't write.
	adminReads = []string{"access_token_key", versionTable}
)

// versionTable is golang-migrate's: the services read it, migrate writes it.
const versionTable = "schema_migrations"

// databaseURLs are the services' addresses, "" for none.
type databaseURLs struct{ auth, webmail, admin string }

// makeDatabaseUsers makes the users the addresses name, or gives them the
// address's password again, and grants each what its service needs and no more.
// conn is the owner's, on the schema in use.
func makeDatabaseUsers(ctx context.Context, conn *pgx.Conn, urls databaseURLs) error {
	listed := func(writes, reads []string) func(table string) string {
		return func(table string) string {
			switch {
			case slices.Contains(writes, table):
				return "SELECT, INSERT, UPDATE, DELETE"
			case slices.Contains(reads, table), table == versionTable:
				return "SELECT"
			}
			return ""
		}
	}
	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT tablename::text FROM pg_tables WHERE schemaname = current_schema()`)
		if err != nil {
			return err
		}
		tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, service := range []struct {
			env, url string
			access   func(table string) string
		}{
			{AuthDatabaseURLEnv, urls.auth, listed(authWrites, authReads)},
			{WebmailDatabaseURLEnv, urls.webmail, listed(webmailWrites, webmailReads)},
			{AdminDatabaseURLEnv, urls.admin, func(table string) string {
				if slices.Contains(adminReads, table) {
					return "SELECT"
				}
				return "SELECT, INSERT, UPDATE, DELETE"
			}},
		} {
			if service.url == "" {
				continue
			}
			if err := makeDatabaseUser(ctx, tx, service.url, tables, service.access); err != nil {
				return fmt.Errorf("%s: %w", service.env, err)
			}
		}
		return nil
	})
}

func makeDatabaseUser(ctx context.Context, tx pgx.Tx, url string, tables []string, access func(table string) string) error {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return err // pgx leaves the password out
	}
	if cfg.User == "" || cfg.Password == "" {
		return errors.New("names no user and password")
	}
	if cfg.User == tx.Conn().Config().User {
		return fmt.Errorf("%s owns the database: the service needs a user of its own", cfg.User)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)`, cfg.User).Scan(&exists); err != nil {
		return err
	}
	user := pgx.Identifier{cfg.User}.Sanitize()
	var statements []string
	if !exists {
		// Without the password, which the database would log with a refusal.
		statements = append(statements, "CREATE ROLE "+user+" LOGIN")
	}
	var password, schema string
	// These statements take no parameters, so the database quotes the password itself.
	if err := tx.QueryRow(ctx, `SELECT quote_literal($1::text), quote_ident(current_schema())`, cfg.Password).Scan(&password, &schema); err != nil {
		return err
	}
	statements = append(statements,
		"ALTER ROLE "+user+" PASSWORD "+password,
		"GRANT USAGE ON SCHEMA "+schema+" TO "+user,
		"REVOKE ALL ON ALL TABLES IN SCHEMA "+schema+" FROM "+user,
		"GRANT USAGE ON ALL SEQUENCES IN SCHEMA "+schema+" TO "+user)
	for _, table := range tables {
		if rights := access(table); rights != "" {
			statements = append(statements, "GRANT "+rights+" ON "+schema+"."+pgx.Identifier{table}.Sanitize()+" TO "+user)
		}
	}
	for _, sql := range statements {
		if _, err := tx.Exec(ctx, sql); err != nil {
			return fmt.Errorf("user %s: %w", cfg.User, err)
		}
	}
	return nil
}
