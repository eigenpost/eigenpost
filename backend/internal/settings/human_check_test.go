package settings

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/turnstile"
)

// The file's check serves until the admin app's is stored; the stored one
// wins, its secret sealed and kept when none is sent, and an empty site key
// turns the check off even over the file's.
func TestSettingsHumanCheck(t *testing.T) {
	f := newFixture(t, file+"turnstile: {siteKey: 1x00000000000000000000AA}\n")
	f.env[turnstile.SecretEnv] = "env-secret"
	check := func(wantKey, wantSecret string) {
		t.Helper()
		key, secret, err := f.store.HumanCheck()
		if err != nil || key != wantKey || secret != wantSecret {
			t.Errorf("HumanCheck = %q, %q, %v; want %q, %q", key, secret, err, wantKey, wantSecret)
		}
	}
	if e := f.store.All()[config.KeyHumanCheck]; e.Value != (HumanCheck{SiteKey: "1x00000000000000000000AA", SecretSet: true}) || e.Source != SourceFile {
		t.Errorf("file's = %+v", e)
	}
	check("1x00000000000000000000AA", "env-secret")

	e := f.put(config.KeyHumanCheck, `{"siteKey":"0x4AAAAAAAexample","secret":"stored-secret"}`)
	if e.Value != (HumanCheck{SiteKey: "0x4AAAAAAAexample", SecretSet: true}) {
		t.Errorf("put = %+v", e.Value)
	}
	if row := f.rows.rows[config.KeyHumanCheck]; row.Sealed == nil || strings.Contains(string(row.Value), "stored-secret") {
		t.Errorf("row = %+v", row)
	}
	check("0x4AAAAAAAexample", "stored-secret")
	f.put(config.KeyHumanCheck, `{"siteKey":"0x4AAAAAAAother","secretSet":true}`)
	check("0x4AAAAAAAother", "stored-secret")

	e = f.put(config.KeyHumanCheck, `{"siteKey":""}`)
	if e.Value != (HumanCheck{}) || f.rows.rows[config.KeyHumanCheck].Sealed != nil {
		t.Errorf("off = %+v, row %+v", e.Value, f.rows.rows[config.KeyHumanCheck])
	}
	check("", "")

	var se *config.SettingError
	for _, c := range []struct{ body, field string }{
		{`{"siteKey":"<script>"}`, "siteKey"},
		{`{"siteKey":"","secret":"s"}`, "siteKey"},
	} {
		if _, err := f.store.Put(context.Background(), config.KeyHumanCheck, []byte(c.body), "user-1"); !errors.As(err, &se) || se.Field != c.field {
			t.Errorf("%s: %v", c.body, err)
		}
	}
	delete(f.env, turnstile.SecretEnv)
	if _, err := f.store.Put(context.Background(), config.KeyHumanCheck, []byte(`{"siteKey":"0x4AAAAAAAexample"}`), "user-1"); !errors.As(err, &se) || se.Field != "secret" {
		t.Errorf("a site key without any secret: %v", err)
	}
}
