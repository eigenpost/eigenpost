//go:build integration

package adminapp

// The admin app's settings and the keys against a real PostgreSQL, on a schema
// of its own (migrationstest.FreshSchemaPool).

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/activity"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/eigenpost/eigenpost/core/server/settings"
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
	return u.ID
}

// Settings in the table, the password sealed by the keyset; a settings
// change is a valid activity entry; rotating from the admin app reseals it
// and dates the new key.
func TestSettings_Integration_SettingsAndKeys(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	ctx := context.Background()
	path, _, _ := initKeyset(t)
	both := bothKeyrings(t)
	keyring := both.Webmail
	cfg, err := config.Parse([]byte(`webmail: "https://mail.example.com"`))
	if err != nil {
		t.Fatal(err)
	}
	store := settings.NewStore(cfg, keyring, both.Admin)
	if err := store.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	userID := newUser(t, pool, "alice@example.org")
	const secret = "system-secret-4"
	if _, err := store.Put(ctx, "systemMail", []byte(`{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"`+secret+`"}`), userID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Put(ctx, "assistants", []byte(`{"enabled":false}`), userID); err != nil {
		t.Fatal(err)
	}
	var value string
	var sealed []byte
	if err := pool.QueryRow(ctx, `SELECT value::text, sealed FROM operator_settings WHERE key = 'systemMail'`).Scan(&value, &sealed); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(value, secret) || strings.Contains(string(sealed), secret) {
		t.Fatalf("the password is in the clear: %s", value)
	}
	if err := activity.NewLog(pool).RecordAdminActivity(ctx, userID, "settings.systemMail", ""); err != nil {
		t.Fatalf("activity: %v", err)
	}

	// Read again as after a restart.
	again := settings.NewStore(cfg, keyring, both.Admin)
	if err := again.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		t.Fatal(err)
	}
	if got, err := again.SystemMailPassword(); err != nil || got != secret {
		t.Fatalf("password = %q, %v", got, err)
	}
	if cfg.Assistants().Enabled {
		t.Error("assistants aren't in force")
	}

	keys := &keyManager{keys: both, pool: pool, logger: quiet, jobs: ctx}
	before, err := keys.List(ctx)
	if err != nil || len(before) != 3 {
		t.Fatalf("keys = %+v, %v", before, err)
	}
	id, err := keys.Rotate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for keys.Resealing() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if keys.Resealing() {
		t.Fatal("resealing didn't end")
	}
	after, err := keys.List(ctx)
	if err != nil || len(after) != 5 {
		t.Fatalf("keys = %+v, %v", after, err)
	}
	for _, k := range after {
		adminActive := k.Admin && k.ID == secrets.FormatKeyID(both.Admin.PrimaryID())
		if k.CreatedAt.IsZero() || k.Active != (k.ID == id || adminActive) {
			t.Errorf("key %+v", k)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT sealed FROM operator_settings WHERE key = 'systemMail'`).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if got := keyring.KeyIDOf(sealed); got != id {
		t.Errorf("the password is sealed by %s, want %s", got, id)
	}
	// The file holds the new key, for the next start.
	if k := loadKeyring(t, path); secrets.FormatKeyID(k.PrimaryID()) != id {
		t.Errorf("the file's primary = %d, want %s", k.PrimaryID(), id)
	}
	if got, err := again.SystemMailPassword(); err != nil || got != secret {
		t.Fatalf("password after rotating = %q, %v", got, err)
	}
}
