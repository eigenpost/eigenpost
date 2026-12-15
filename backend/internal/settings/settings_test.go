package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// memRows keeps rows in memory.
type memRows struct {
	mu   sync.Mutex
	rows map[string]Row
}

func newMemRows() *memRows { return &memRows{rows: map[string]Row{}} }

func (m *memRows) ListSettings(context.Context) ([]Row, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Row{}
	for _, r := range m.rows {
		out = append(out, r)
	}
	return out, nil
}

func (m *memRows) PutSetting(_ context.Context, row Row) error {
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

// xorSealer seals by XOR with the associated data, so a value opens only
// where it was sealed, and never holds the plain text.
type xorSealer struct{}

func (xorSealer) Seal(plain, ad []byte) ([]byte, error) {
	out := make([]byte, len(plain)+1)
	out[0] = 's'
	for i, b := range plain {
		out[i+1] = b ^ ad[i%len(ad)] ^ 0x5a
	}
	return out, nil
}

func (xorSealer) Open(sealed, ad []byte) ([]byte, error) {
	if len(sealed) == 0 || sealed[0] != 's' {
		return nil, errors.New("not sealed")
	}
	out := make([]byte, len(sealed)-1)
	for i, b := range sealed[1:] {
		out[i] = b ^ ad[i%len(ad)] ^ 0x5a
	}
	return out, nil
}

const file = `
servers:
  - domains: ["example.com"]
    imap: {host: "mail.example.com", port: 993, tls: "tls"}
    smtp: {host: "mail.example.com", port: 465, tls: "tls"}
webmail: "https://mail.example.com"
`

type fixture struct {
	t     *testing.T
	cfg   *config.Config
	rows  *memRows
	store *Store
	env   map[string]string
}

func newFixture(t *testing.T, yaml string) *fixture {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, cfg: cfg, rows: newMemRows(), env: map[string]string{}}
	f.store = NewStore(cfg, xorSealer{})
	f.store.env = func(k string) string { return f.env[k] }
	if err := f.store.Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) put(key, body string) Entry {
	f.t.Helper()
	e, err := f.store.Put(context.Background(), key, []byte(body), "user-1")
	if err != nil {
		f.t.Fatalf("put %s: %v", key, err)
	}
	if e.Source != SourceDashboard {
		f.t.Fatalf("put %s: source %s", key, e.Source)
	}
	return e
}

// asJSON is v as the API writes it, decoded again.
func asJSON(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustJSON(t *testing.T, s string) any {
	t.Helper()
	var out any
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Every setting answers its value and where it comes from: the file's, or
// the default when the file says nothing.
func TestSettingsFromFileAndDefault(t *testing.T) {
	f := newFixture(t, file)
	want := map[string]string{
		"assistants":  `{"value":{"enabled":true},"source":"default","fileSet":false}`,
		"mailServers": `{"value":{"default":null,"domains":[{"domain":"example.com","server":{"imap":{"host":"mail.example.com","port":993,"tls":"tls"},"smtp":{"host":"mail.example.com","port":465,"tls":"tls"},"sieve":null}}]},"source":"file","fileSet":true}`,
		"webmail":     `{"value":{"url":"https://mail.example.com"},"source":"file","fileSet":true}`,
		"systemMail":  `{"value":{"address":"","name":"","mailbox":"","smtp":{"host":"","port":0,"tls":"tls"},"username":"","passwordSet":false,"invitations":{"address":"","mailbox":"","username":"","passwordSet":false}},"source":"default","fileSet":false}`,
		"adminHosts":  `{"value":{"hosts":[]},"source":"default","fileSet":false}`,
		"humanCheck":  `{"value":{"siteKey":"","secretSet":false},"source":"default","fileSet":false}`,
		// Nothing older to read in: everyone may do both.
		"access": `{"value":{"rules":[` + allServicesOn + `,{"match":"*","signIn":true,"addAccount":true}],"domains":[],"blocklist":[]},"source":"default","fileSet":false}`,
	}
	all := f.store.All()
	if len(all) != len(want) {
		t.Fatalf("%d settings, want %d", len(all), len(want))
	}
	for key, w := range want {
		if got := asJSON(t, all[key]); !reflect.DeepEqual(got, mustJSON(t, w)) {
			t.Errorf("%s = %v\nwant %v", key, got, w)
		}
	}
}

// Each key, set in the admin app, serves at once through the configuration,
// and going back serves the file's again.
func TestSettingsPutEachKey(t *testing.T) {
	f := newFixture(t, file)
	c := f.cfg

	f.put("assistants", `{"enabled":false}`)
	if c.AssistantsAllowed("alice@example.org") {
		t.Error("assistants stay on")
	}
	f.put("assistants", `{"enabled":true}`)
	if !c.AssistantsAllowed("alice@example.org") {
		t.Error("assistants stay off")
	}
	e := f.put("mailServers", `{"default":{"imap":{"host":"IMAP.example.net","port":993,"tls":"tls"},"smtp":{"host":"smtp.example.net","port":587,"tls":"starttls"},"sieve":null},
		"domains":[{"domain":"example.org","server":{"imap":{"host":"imap.example.org","port":993,"tls":"tls"},"smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"sieve":{"host":"imap.example.org","port":4190,"tls":"starttls"}}}]}`)
	if v := e.Value.(MailServers); v.Default.IMAP.Host != "imap.example.net" {
		t.Errorf("the host isn't lower-cased: %+v", v.Default)
	}
	if s, ok := c.ServerFor("example.org"); !ok || s.IMAP.Host != "imap.example.org" || s.Sieve == nil {
		t.Errorf("example.org = %+v", s)
	}
	if s, ok := c.ServerFor("example.net"); !ok || s.IMAP.Host != "imap.example.net" || !s.IsDefault {
		t.Errorf("the default = %+v", s)
	}
	f.put("webmail", `{"url":"https://webmail.example.org/"}`)
	if c.Webmail() != "https://webmail.example.org" {
		t.Errorf("webmail = %q", c.Webmail())
	}
	f.put("systemMail", `{"address":"Mail <no-reply@example.org>","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"system-secret-1"}`)
	if m, ok := c.SystemMailbox(); !ok || m.Username != "no-reply@example.org" || m.Server.Host != "smtp.example.org" {
		t.Errorf("system mail = %+v", m)
	}
	f.put("adminHosts", `{"hosts":["Admin.example.org"]}`)
	if !c.IsAdminHost("admin.example.org") {
		t.Error("adminHosts doesn't apply")
	}

	// Back to the file's.
	for _, key := range Keys {
		e, err := f.store.Delete(context.Background(), key)
		if err != nil {
			t.Fatalf("delete %s: %v", key, err)
		}
		if e.Source == SourceDashboard {
			t.Errorf("%s: still the admin app's", key)
		}
	}
	if c.Webmail() != "https://mail.example.com" || c.IsAdminHost("admin.example.org") {
		t.Error("the file's values don't serve again")
	}
	if _, ok := c.SystemMailbox(); ok {
		t.Error("system mail stayed")
	}
}

// A value that doesn't pass is refused with the field at fault, and nothing
// changes.
func TestSettingsRefused(t *testing.T) {
	f := newFixture(t, `{}`)
	for _, c := range []struct{ key, body, field string }{
		{"assistants", `{}`, "enabled"},
		// The lists of earlier releases are gone, not quietly dropped.
		{"assistants", `{"enabled":true,"allow":["example.org"]}`, ""},
		{"mailServers", `{"default":{"imap":{"host":"","port":993,"tls":"tls"},"smtp":{"host":"s","port":465,"tls":"tls"}},"domains":[]}`, "default.imap.host"},
		{"mailServers", `{"default":null,"domains":[{"domain":"alice@example.org","server":{"imap":{"host":"i","port":993,"tls":"tls"},"smtp":{"host":"s","port":465,"tls":"tls"}}}]}`, "domains[0].domain"},
		{"mailServers", `{"default":null,"domains":[{"domain":"example.org","server":{"imap":{"host":"i","port":993,"tls":"tls"},"smtp":{"host":"s","port":0,"tls":"tls"}}}]}`, "domains[0].server.smtp.port"},
		{"webmail", `{"url":"http://mail.example.com"}`, "url"},
		{"systemMail", `{"address":"not an address","smtp":{"host":"s","port":465,"tls":"tls"},"username":""}`, "address"},
		{"systemMail", `{"address":"no-reply@example.org","smtp":{"host":"s","port":465,"tls":"tls"},"username":""}`, ""},
		{"adminHosts", `{"hosts":["admin.example.org/x"]}`, "hosts[0]"},
	} {
		_, err := f.store.Put(context.Background(), c.key, []byte(c.body), "user-1")
		var se *config.SettingError
		if !errors.As(err, &se) || se.Field != c.field {
			t.Errorf("%s %s: %v, want field %q", c.key, c.body, err, c.field)
		}
	}
	if len(f.rows.rows) != 0 {
		t.Errorf("refused values were kept: %v", f.rows.rows)
	}
	// The older lists are set on the access rules now.
	for _, key := range []string{"push", "signIn", "addAccount", "externalAccounts"} {
		if _, err := f.store.Put(context.Background(), key, []byte(`{}`), "user-1"); !errors.Is(err, ErrUnknownKey) {
			t.Errorf("%s: %v, want an unknown key", key, err)
		}
	}
}

// The system mailbox's password is kept sealed, never shown back, kept when
// left out, and the environment's serves when the admin app has none.
func TestSettingsSystemMailPassword(t *testing.T) {
	f := newFixture(t, file)
	const secret = "system-secret-2"
	e := f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":"no-reply@example.org","password":"`+secret+`"}`)
	if !e.Value.(SystemMail).PasswordSet {
		t.Error("passwordSet is false")
	}
	row := f.rows.rows["systemMail"]
	if bytes.Contains(row.Sealed, []byte(secret)) || strings.Contains(string(row.Value), secret) || strings.Contains(string(row.Value), "password\"") {
		t.Errorf("the row holds the password: %s / %q", row.Value, row.Sealed)
	}
	if got := asJSON(t, f.store.All()); strings.Contains(mustString(t, got), secret) {
		t.Error("the settings show the password")
	}
	if got, err := f.store.SystemMailPassword(); err != nil || got != secret {
		t.Errorf("password = %q, %v", got, err)
	}
	// Sent back as read, with no password: the stored one stays.
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":587,"tls":"starttls"},"username":"no-reply@example.org","passwordSet":true}`)
	if got, err := f.store.SystemMailPassword(); err != nil || got != secret {
		t.Errorf("password after an edit = %q, %v", got, err)
	}
	// An empty one clears it; the environment's then serves.
	f.env[SystemMailSecretEnv] = "env-secret"
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":587,"tls":"starttls"},"username":"no-reply@example.org","password":""}`)
	if got, err := f.store.SystemMailPassword(); err != nil || got != "env-secret" {
		t.Errorf("password = %q, %v", got, err)
	}
	if f.store.SystemMailToken() {
		t.Error("the admin app's sender sends a token")
	}
}

// A sender without a username signs in as no one: an empty password removes
// the stored one, and the environment's isn't counted as set.
func TestSettingsSystemMailWithoutSignIn(t *testing.T) {
	f := newFixture(t, file)
	f.env[SystemMailSecretEnv] = "env-secret"
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":"no-reply@example.org","password":"system-secret-3"}`)
	e := f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":"","password":""}`)
	if v := e.Value.(SystemMail); v.PasswordSet || v.Username != "" {
		t.Errorf("value = %+v", v)
	}
	if f.rows.rows["systemMail"].Sealed != nil {
		t.Error("the stored password stays")
	}
	if m, ok := f.cfg.SystemMailbox(); !ok || m.Username != "" {
		t.Errorf("sender in force = %+v, %v", m, ok)
	}
	// Left out, a stored password stays, even unused.
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":"","password":"system-secret-4"}`)
	e = f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":25,"tls":"starttls"},"username":""}`)
	if !e.Value.(SystemMail).PasswordSet || f.rows.rows["systemMail"].Sealed == nil {
		t.Error("an omitted password removed the stored one")
	}
}

func mustString(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A store opened again (a restart) serves what was kept; a stored value that
// no longer passes is skipped for the file's.
func TestSettingsReopen(t *testing.T) {
	f := newFixture(t, file)
	f.put("assistants", `{"enabled":false}`)
	f.rows.rows["webmail"] = Row{Key: "webmail", Value: json.RawMessage(`{"url":"ftp://nowhere"}`)}

	cfg, err := config.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	again := NewStore(cfg, xorSealer{})
	if err := again.Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	if cfg.Assistants().Enabled {
		t.Error("the kept assistants don't serve")
	}
	if e, err := again.Get("webmail"); err != nil || e.Source != SourceFile || cfg.Webmail() != "https://mail.example.com" {
		t.Errorf("webmail = %+v, %v", e, err)
	}
}

// Without a database, the file's settings serve and nothing can be kept.
func TestSettingsWithoutDatabase(t *testing.T) {
	cfg, err := config.Parse([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(cfg, xorSealer{})
	if _, err := s.Put(context.Background(), "webmail", []byte(`{"url":"https://mail.example.org"}`), "user-1"); !errors.Is(err, ErrNoDatabase) {
		t.Errorf("put = %v", err)
	}
	if e, err := s.Get("webmail"); err != nil || e.Source != SourceFile {
		t.Errorf("webmail = %+v, %v", e, err)
	}
}

// The webmail address can't go while system mail needs it for its links.
func TestSettingsWebmailNeededBySystemMail(t *testing.T) {
	f := newFixture(t, `{}`)
	f.put("webmail", `{"url":"https://mail.example.org"}`)
	f.put("systemMail", `{"address":"no-reply@example.org","smtp":{"host":"smtp.example.org","port":465,"tls":"tls"},"username":""}`)
	var se *config.SettingError
	if _, err := f.store.Delete(context.Background(), "webmail"); !errors.As(err, &se) {
		t.Fatalf("delete webmail = %v", err)
	}
	if f.cfg.Webmail() != "https://mail.example.org" {
		t.Error("webmail went")
	}
}

// allServicesOn is every outside service's rule with both uses on, in the
// table's order.
var allServicesOn = func() string {
	var parts []string
	for _, name := range config.ExternalServices {
		parts = append(parts, `{"match":"service:`+name+`","signIn":true,"addAccount":true}`)
	}
	return strings.Join(parts, ",")
}()

// olderLists is a file with every older key: the lists and the services'
// rules.
const olderLists = file + `signin:
  allow: ["example.com", "example.org"]
  block: ["bob@example.com"]
addAccount:
  block: ["biz.example"]
externalAccounts:
  services:
    yahoo: {signIn: false}
`

// accessJSON is the rules cfg has in force, as the access setting writes
// them.
func accessJSON(t *testing.T, cfg *config.Config) any {
	t.Helper()
	return asJSON(t, accessOf(cfg.AccessRules(), nil, nil))
}

// Without stored rules, the older lists, the file's and those an older admin
// app kept, are read into rules once and stored: those then decide alone,
// whatever the file says later.
func TestSettingsKeepOlderAccess(t *testing.T) {
	// What the older lists decided, read without a store.
	before, err := config.Parse([]byte(olderLists))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, olderLists)
	row, ok := f.rows.rows["access"]
	if !ok {
		t.Fatal("the older lists weren't stored as access rules")
	}
	var stored any
	if err := json.Unmarshal(row.Value, &stored); err != nil {
		t.Fatal(err)
	}
	if want := accessJSON(t, before); !reflect.DeepEqual(stored, want) {
		t.Errorf("stored %v\nwant %v", stored, want)
	}
	if e := f.store.All()["access"]; e.Source != SourceDashboard {
		t.Errorf("access source = %s", e.Source)
	}

	// A restart on a file whose lists changed keeps the stored rules.
	cfg, err := config.Parse([]byte(file + "signin: {allow: [example.net]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewStore(cfg, xorSealer{}).Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	if got := accessJSON(t, cfg); !reflect.DeepEqual(got, stored) {
		t.Errorf("after the file changed: %v\nwant %v", got, stored)
	}
	if !reflect.DeepEqual(f.rows.rows["access"], row) {
		t.Error("the stored rules were written again")
	}
}

// Lists and services' rules an older admin app kept, the earliest shape
// among them, are read in with the file's, theirs winning.
func TestSettingsKeepOlderStoredAccess(t *testing.T) {
	rows := newMemRows()
	rows.rows["signIn"] = Row{Key: "signIn", Value: json.RawMessage(`{"allow":["example.net"],"block":[]}`)}
	rows.rows["externalAccounts"] = Row{Key: "externalAccounts", Value: json.RawMessage(`{"services":{` +
		`"google":{"enabled":true,"signIn":{"mode":"none","domains":[]},"addAccount":false}}}`)}
	cfg, err := config.Parse([]byte(file + "signin: {allow: [example.com]}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewStore(cfg, xorSealer{}).Open(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	if _, ok := rows.rows["access"]; !ok {
		t.Fatal("no access rules stored")
	}
	rules := cfg.AccessRules()
	has := func(match string, signIn, add bool) bool {
		for _, r := range rules {
			if r.Match == match {
				return r.SignIn == signIn && r.AddAccount == add
			}
		}
		return false
	}
	switch {
	case !has("example.net", true, true):
		t.Errorf("the kept sign-in list isn't in the rules: %+v", rules)
	case has("example.com", true, true):
		t.Errorf("the file's list won over the kept one: %+v", rules)
	case !has("service:google", false, false):
		t.Errorf("the kept google rule isn't in the rules: %+v", rules)
	}
}

// Stored access rules that no longer pass are never replaced by the older
// lists.
func TestSettingsKeepOlderAccessLeavesStoredRules(t *testing.T) {
	rows := newMemRows()
	bad := Row{Key: "access", Value: json.RawMessage(`{"rules":[{"match":"own","signIn":true}]}`)}
	rows.rows["access"] = bad
	cfg, err := config.Parse([]byte(olderLists))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewStore(cfg, xorSealer{}).Open(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rows.rows["access"], bad) {
		t.Errorf("the stored rules were replaced: %s", rows.rows["access"].Value)
	}
}
