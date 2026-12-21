package adminapp

import (
	"bytes"
	"encoding/base64"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/migrations"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/eigenpost/eigenpost/core/server/secrets/secretstest"
)

// withMasterKey sets EIGENPOST_MASTER_KEY to a fresh test-only key and returns it.
func withMasterKey(t *testing.T) []byte {
	t.Helper()
	master := secretstest.MasterKey(t)
	t.Setenv("EIGENPOST_MASTER_KEY", base64.StdEncoding.EncodeToString(master))
	return master
}

// keyIDs reads "raw <id>" and "primary <id>" lines.
func keyIDs(t *testing.T, out string) map[string]string {
	t.Helper()
	ids := map[string]string{}
	for line := range strings.Lines(out) {
		name, id, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			t.Fatalf("unexpected output line %q", line)
		}
		ids[name] = id
	}
	return ids
}

func TestKeysInit(t *testing.T) {
	master := withMasterKey(t)
	path := filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	ids := keyIDs(t, stdout.String())
	if ids["raw"] == "" || ids["primary"] == "" || ids["raw"] == ids["primary"] {
		t.Fatalf("output = %q", stdout.String())
	}

	k, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secrets.FormatKeyID(k.PrimaryID()) != ids["primary"] {
		t.Fatalf("primary = %d, output said %s", k.PrimaryID(), ids["primary"])
	}
	legacy := secretstest.LegacySeal(t, master, []byte("hunter2"))
	if got, err := k.Open(legacy, auth.IMAPSecretColumn.AD("a1")); err != nil || string(got) != "hunter2" {
		t.Fatalf("legacy value = %q, %v", got, err)
	}

	// The file may hold the only copy of a key: init never overwrites it.
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("second init exit %d, want 1", code)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("second init changed the file")
	}
	if !strings.Contains(stderr.String(), "already exists") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestKeysInitNeedsMasterKey(t *testing.T) {
	t.Setenv("EIGENPOST_MASTER_KEY", "")
	path := filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a keyset was written without a master key: %v", err)
	}
}

func TestKeysAdd(t *testing.T) {
	master := withMasterKey(t)
	path := filepath.Join(t.TempDir(), "keyset.json")
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"init", "--out", path}, &stdout, &stderr); code != 0 {
		t.Fatalf("init exit %d: %s", code, stderr.String())
	}
	first := keyIDs(t, stdout.String())
	before, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := before.Seal([]byte("hunter2"), auth.IMAPSecretColumn.AD("a1"))
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(secrets.KeysetFileEnvVar, path)
	stdout.Reset()
	if code := runKeysCommand([]string{"add"}, &stdout, &stderr); code != 0 {
		t.Fatalf("add exit %d: %s", code, stderr.String())
	}
	added := keyIDs(t, stdout.String())["primary"]
	if added == "" || added == first["primary"] {
		t.Fatalf("add output = %q", stdout.String())
	}
	k, err := secrets.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if secrets.FormatKeyID(k.PrimaryID()) != added {
		t.Fatalf("primary = %d, want %s", k.PrimaryID(), added)
	}
	// The old keys stay for reading.
	if got, err := k.Open(sealed, auth.IMAPSecretColumn.AD("a1")); err != nil || string(got) != "hunter2" {
		t.Fatalf("old primary's value = %q, %v", got, err)
	}
	if got, err := k.Open(secretstest.LegacySeal(t, master, []byte("hunter2")), nil); err != nil || string(got) != "hunter2" {
		t.Fatalf("legacy value = %q, %v", got, err)
	}
}

func TestKeysUsage(t *testing.T) {
	t.Setenv(secrets.KeysetFileEnvVar, "")
	for _, args := range [][]string{
		{},
		{"nope"},
		{"init"},
		{"init", "--out"},
		{"add", "extra"},
		{"rotate", "extra"},
		{"retire"},
	} {
		var stdout, stderr bytes.Buffer
		if code := runKeysCommand(args, &stdout, &stderr); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), "usage") {
			t.Errorf("%q: stderr = %q", args, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	if code := runKeysCommand([]string{"add"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), secrets.KeysetFileEnvVar) {
		t.Errorf("add without a keyset: exit %d, %q", code, stderr.String())
	}
}

// TestSealedColumnsCoverEverySecret reads every sealed column the migrations
// create and requires each in sealedColumns, which keys rotate re-seals, or in
// notRotated with its reason: a column left out keeps values only the old key
// opens, so retiring that key would make them unreadable.
func TestSealedColumnsCoverEverySecret(t *testing.T) {
	notRotated := map[string]string{
		// Its AD is the link's token hash, not a row id, and a row lives ten
		// minutes: a link made just before a key is retired is made again.
		"device_setup_links.profile_encrypted": "rows live ten minutes",
	}
	migrated := migratedSealedColumns(t)
	listed := make(map[string]bool)
	for _, c := range sealedColumns() {
		listed[c.Column.String()] = true
		if !migrated[c.Column.String()] {
			t.Errorf("sealedColumns names %s, which no migration creates", c)
		}
	}
	for c := range migrated {
		if !listed[c] && notRotated[c] == "" {
			t.Errorf("%s is sealed but keys rotate skips it: add it to sealedColumns, or to notRotated with the reason", c)
		}
	}
	for c := range notRotated {
		if !migrated[c] {
			t.Errorf("notRotated names %s, which no migration creates", c)
		}
	}
	if got := string(auth.PushPrivateKeyColumn.AD("1")); got != "push_keys.private_key_encrypted:1" {
		t.Errorf("push AD = %q", got)
	}
}

// migratedSealedColumns returns "table.column" for every BYTEA column named
// sealed, *_sealed or *_encrypted that the up migrations leave in place.
func migratedSealedColumns(t *testing.T) map[string]bool {
	t.Helper()
	table := regexp.MustCompile(`(?i)^\s*(?:CREATE|ALTER) TABLE (?:IF NOT EXISTS )?(\w+)`)
	column := regexp.MustCompile(`(?i)(?:^\s*|ADD COLUMN (?:IF NOT EXISTS )?)(sealed|\w+_sealed|\w+_encrypted)\s+BYTEA\b`)
	dropTable := regexp.MustCompile(`(?i)^\s*DROP TABLE (?:IF EXISTS )?(\w+)`)
	dropColumn := regexp.MustCompile(`(?i)DROP COLUMN (?:IF EXISTS )?(\w+)`)
	files, err := fs.Glob(migrations.Files, "*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]bool)
	for _, name := range files { // Glob returns them sorted, so in order
		body, err := fs.ReadFile(migrations.Files, name)
		if err != nil {
			t.Fatal(err)
		}
		current := ""
		for _, line := range strings.Split(string(body), "\n") {
			if m := table.FindStringSubmatch(line); m != nil {
				current = m[1]
			}
			if m := dropTable.FindStringSubmatch(line); m != nil {
				for c := range out {
					if strings.HasPrefix(c, m[1]+".") {
						delete(out, c)
					}
				}
			}
			if m := dropColumn.FindStringSubmatch(line); m != nil {
				delete(out, current+"."+m[1])
			}
			if m := column.FindStringSubmatch(line); m != nil {
				out[current+"."+m[1]] = true
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("no sealed column found in the migrations")
	}
	return out
}

// Without a writable folder for the admin's keyset the webmail's stands in, so
// an upgrade still starts; with one, the admin gets its own, kept on restart.
func TestAdminKeyset(t *testing.T) {
	withMasterKey(t)
	path := filepath.Join(t.TempDir(), "keyset.json")
	if err := app.KeysInit(path, io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Setenv(secrets.KeysetFileEnvVar, path)
	alone, err := app.LoadKeyrings()
	if err != nil || len(alone.Files()) != 1 || alone.Admin.PrimaryID() != alone.Webmail.PrimaryID() {
		t.Fatalf("without an admin keyset: %d keysets, %v", len(alone.Files()), err)
	}

	if err := app.EnsureAdminKeyset(slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	both, err := app.LoadKeyrings()
	if err != nil || len(both.Files()) != 2 {
		t.Fatalf("with one: %d keysets, %v", len(both.Files()), err)
	}
	if err := app.EnsureAdminKeyset(slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	again, err := app.LoadKeyrings()
	if err != nil || again.Admin.PrimaryID() != both.Admin.PrimaryID() {
		t.Fatalf("a restart replaced the admin's keyset: %v", err)
	}

	t.Setenv(secrets.KeysetFileEnvVar, filepath.Join(t.TempDir(), "gone", "keyset.json"))
	if err := app.EnsureAdminKeyset(slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("a folder it can't write stops the start: %v", err)
	}

	// A damaged keyset must stop the start, never pass for a missing one.
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), secrets.AdminKeysetName), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(secrets.KeysetFileEnvVar, path)
	if _, err := app.LoadKeyrings(); err == nil {
		t.Fatal("a damaged admin keyset loaded")
	}
}
