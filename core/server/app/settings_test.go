package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/eigenpost/eigenpost/core/server/secrets/secretstest"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/core/server/web"
)

// The first start without a keyset makes one, as `keys init` does, readable
// by the server alone; later starts keep it.
func TestEnsureKeysetMakesOne(t *testing.T) {
	master := setMasterKey(t)
	dir := filepath.Join(t.TempDir(), "data")
	t.Setenv(secrets.KeysetFileEnvVar, "")
	t.Setenv(secrets.DataDirEnvVar, dir)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))

	path, err := ensureKeyset(logger)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(dir, "keyset.json") {
		t.Errorf("path = %s", path)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("keyset mode = %v, %v", info.Mode(), err)
	}
	if !strings.Contains(logs.String(), "keyset created") {
		t.Errorf("not logged:\n%s", logs.String())
	}
	k, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Like `keys init`: what the master key sealed still opens.
	legacy := secretstest.LegacySeal(t, master, []byte("hunter2"))
	if got, err := k.Open(legacy, auth.IMAPSecretColumn.AD("a1")); err != nil || string(got) != "hunter2" {
		t.Fatalf("legacy value = %q, %v", got, err)
	}
	if strings.Contains(logs.String(), "hunter2") {
		t.Error("a value reached the log")
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if again, err := ensureKeyset(logger); err != nil || again != path {
		t.Fatalf("second start: %s, %v", again, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || logs.Len() != 0 {
		t.Error("the second start changed the keyset")
	}
	if DataDir(path) != dir {
		t.Errorf("dataDir = %s", DataDir(path))
	}

	// EIGENPOST_KEYSET_FILE wins, and names where the data folder is without
	// EIGENPOST_DATA_DIR.
	named := filepath.Join(t.TempDir(), "keys", "named.json")
	t.Setenv(secrets.KeysetFileEnvVar, named)
	t.Setenv(secrets.DataDirEnvVar, "")
	if got, err := ensureKeyset(logger); err != nil || got != named {
		t.Fatalf("named keyset: %s, %v", got, err)
	}
	if DataDir(named) != filepath.Dir(named) {
		t.Errorf("dataDir = %s", DataDir(named))
	}
}

func TestEnsureKeysetNeedsSomewhere(t *testing.T) {
	setMasterKey(t)
	t.Setenv(secrets.KeysetFileEnvVar, "")
	t.Setenv(secrets.DataDirEnvVar, "")
	if _, err := ensureKeyset(slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil {
		t.Fatal("no error without anywhere to keep the keyset")
	}
}

// memRows keeps settings in memory.
type memRows struct {
	mu   sync.Mutex
	rows map[string]settings.Row
}

func (m *memRows) ListSettings(context.Context) ([]settings.Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []settings.Row{}
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memRows) PutSetting(_ context.Context, row settings.Row) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows[row.Key] = row
	return nil
}

func (m *memRows) DeleteSetting(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.rows[key]
	delete(m.rows, key)
	return ok, nil
}

// A change in the admin app reaches what the server built at start, with no
// restart: the access rules with the bundled domains, the sender of
// Eigenpost's own mail and the hosts the admin app is served at.
func TestSettingsReachTheServer(t *testing.T) {
	cfg, err := config.Parse([]byte(testBundled + `
webmail: "https://mail.example.com"
`))
	if err != nil {
		t.Fatal(err)
	}
	resolver := discovery.New(cfg, discovery.WithBundledDomains(func(context.Context) ([]string, error) {
		return []string{"example.org"}, nil
	}))
	if err := resolver.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	rules := accessRules(cfg, resolver, nil)
	signIn := func(address string) bool { return rules.SignIn(context.Background(), address, "") }
	store := settings.NewStore(cfg, secretstest.Keyring(t), secretstest.Keyring(t))
	if err := store.Open(context.Background(), &memRows{rows: map[string]settings.Row{}}); err != nil {
		t.Fatal(err)
	}
	mailer := &systemMailer{cfg: cfg, settings: store}
	site := web.ByHost(cfg.IsAdminHost, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(299) }), http.NotFoundHandler())
	admin := func(host string) bool {
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, httptest.NewRequest("GET", "http://"+host+"/", nil))
		return rec.Code == 299
	}
	if !signIn("alice@example.com") || mailer.MailOn() || admin("admin.example.net") {
		t.Fatal("the start isn't as the file says")
	}

	put := func(key, body string) {
		t.Helper()
		if _, err := store.Put(context.Background(), key, []byte(body), ""); err != nil {
			t.Fatalf("put %s: %v", key, err)
		}
	}
	put("access", `{"rules":[{"match":"example.net","signIn":true,"addAccount":true},`+
		`{"match":"example.org","signIn":false,"addAccount":false},{"match":"*","signIn":false,"addAccount":true}]}`)
	put("systemMail", `{"address":"no-reply@example.net","smtp":{"host":"smtp.example.net","port":465,"tls":"tls"},"username":"","password":"system-secret-3"}`)
	put("adminHosts", `{"hosts":["admin.example.net"]}`)
	switch {
	case !signIn("alice@example.net"), signIn("alice@example.com"):
		t.Error("the access rules don't follow")
	case signIn("alice@example.org"):
		t.Error("a rule doesn't refuse a bundled domain")
	case !mailer.MailOn():
		t.Error("system mail isn't on")
	case !admin("admin.example.net:8080"), admin("mail.example.com"):
		t.Error("the admin hosts don't follow")
	}
	if got, err := store.SystemMailPassword(); err != nil || got != "system-secret-3" {
		t.Errorf("password = %q, %v", got, err)
	}
}

// setMasterKey sets EIGENPOST_MASTER_KEY to a fresh test-only key and returns it.
func setMasterKey(t *testing.T) []byte {
	t.Helper()
	master := secretstest.MasterKey(t)
	t.Setenv("EIGENPOST_MASTER_KEY", base64.StdEncoding.EncodeToString(master))
	return master
}
