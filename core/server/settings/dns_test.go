package settings

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/config"
)

// The DNS provider is a setting only beside a bundled server.
func TestSettingsDNSBundledOnly(t *testing.T) {
	f := newFixture(t, file)
	if _, ok := f.store.All()[config.KeyDNS]; ok {
		t.Error("dns listed without a bundled server")
	}
	if _, err := f.store.Put(context.Background(), config.KeyDNS, []byte(`{"provider":"cloudflare","token":"t"}`), "user-1"); !errors.Is(err, ErrUnknownKey) {
		t.Errorf("put without a bundled server: %v", err)
	}
}

// The token is sealed, never shown; one left out keeps the stored one, and
// disconnecting removes it.
func TestSettingsDNSToken(t *testing.T) {
	f := newFixture(t, bundledFile)
	none := f.store.All()[config.KeyDNS]
	if !reflect.DeepEqual(none.Value, DNS{Fields: map[string]string{}, Zones: []string{}, Warnings: []string{}}) || none.Source != SourceDefault {
		t.Errorf("none = %+v", none)
	}
	e := f.put(config.KeyDNS, `{"provider":"cloudflare","token":"cf-token","zones":["example.com"],"warnings":["more_zones"]}`)
	want := DNS{Provider: config.DNSCloudflare, Fields: map[string]string{}, TokenSet: true, Zones: []string{"example.com"}, Warnings: []string{"more_zones"}}
	if !reflect.DeepEqual(e.Value, want) {
		t.Errorf("put = %+v, want %+v", e.Value, want)
	}
	if row := f.rows.rows[config.KeyDNS]; row.Sealed == nil || strings.Contains(string(row.Value), "cf-token") || strings.Contains(string(row.Sealed), "cf-token") {
		t.Errorf("row = %+v", row)
	}
	if got, err := f.store.DNSToken(); err != nil || got != "cf-token" {
		t.Errorf("DNSToken = %q, %v", got, err)
	}
	if f.cfg.DNS().Provider != config.DNSCloudflare {
		t.Error("the provider isn't in force")
	}
	f.put(config.KeyDNS, `{"provider":"cloudflare","tokenSet":true,"zones":[],"warnings":[]}`)
	if got, _ := f.store.DNSToken(); got != "cf-token" {
		t.Errorf("token after a put without one = %q", got)
	}
	if _, err := f.store.Put(context.Background(), config.KeyDNS, []byte(`{"provider":"other","token":"x"}`), "user-1"); err == nil {
		t.Error("an unknown provider was taken")
	}
	var se *config.SettingError
	if _, err := f.store.Put(context.Background(), config.KeyDNS, []byte(`{"provider":"route53","token":"x"}`), "user-1"); !errors.As(err, &se) || se.Field != "fields.accessKeyId" {
		t.Errorf("route53 without its key ID: %v", err)
	}
	e = f.put(config.KeyDNS, `{"provider":"rfc2136","fields":{"server":"ns1.example.com:53","keyName":"eigenpost"},"token":"tsig"}`)
	fields := map[string]string{"server": "ns1.example.com:53", "keyName": "eigenpost", "keyAlgorithm": "hmac-sha256"}
	if v := e.Value.(DNS); !reflect.DeepEqual(v.Fields, fields) || !reflect.DeepEqual(f.cfg.DNS().Fields, fields) {
		t.Errorf("rfc2136 = %+v, in force %+v", v, f.cfg.DNS())
	}
	e, err := f.store.Delete(context.Background(), config.KeyDNS)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Value.(DNS); v.Provider != "" || v.TokenSet || f.cfg.DNS().Provider != "" {
		t.Errorf("after disconnecting: %+v, in force %q", v, f.cfg.DNS().Provider)
	}
	if _, ok := f.rows.rows[config.KeyDNS]; ok {
		t.Error("the row is kept")
	}
}

// The file's provider takes its token from the environment; disconnecting
// in the admin app turns it off over the file.
func TestSettingsDNSFromFile(t *testing.T) {
	f := newFixture(t, bundledFile+"dns: {provider: route53, accessKeyId: AKIAEXAMPLE00000}\n")
	f.env[DNSTokenEnv] = "env-token"
	e := f.store.All()[config.KeyDNS]
	if v := e.Value.(DNS); v.Provider != config.DNSRoute53 || v.Fields["region"] != "us-east-1" || !v.TokenSet || e.Source != SourceFile {
		t.Errorf("file = %+v", e)
	}
	if got, _ := f.store.DNSToken(); got != "env-token" {
		t.Errorf("DNSToken = %q", got)
	}
	e, err := f.store.Delete(context.Background(), config.KeyDNS)
	if err != nil {
		t.Fatal(err)
	}
	if v := e.Value.(DNS); v.Provider != "" || v.TokenSet || f.cfg.DNS().Provider != "" {
		t.Errorf("after disconnecting: %+v, in force %q", v, f.cfg.DNS().Provider)
	}
	// It stays off past a restart.
	again := NewStore(f.cfg, xorSealer{}, xorSealer{})
	if err := again.Open(context.Background(), f.rows); err != nil {
		t.Fatal(err)
	}
	if f.cfg.DNS().Provider != "" {
		t.Error("the file's provider came back")
	}
}

// With the webmail's keys alone the DNS token stays closed, and what the
// webmail opens itself still opens.
func TestDNSTokenNeedsAdminKeys(t *testing.T) {
	f := newFixture(t, bundledFile)
	ctx := context.Background()
	f.store = NewStore(f.cfg, xorSealer{}, offsetSealer{})
	if err := f.store.Open(ctx, f.rows); err != nil {
		t.Fatal(err)
	}
	for key, body := range map[string]string{
		config.KeyDNS:        `{"provider":"cloudflare","token":"dns-token"}`,
		config.KeyHumanCheck: `{"siteKey":"0x4AAAAAAAexample","secret":"check-secret"}`,
	} {
		if _, err := f.store.Put(ctx, key, []byte(body), "admin"); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if got, err := f.store.DNSToken(); err != nil || got != "dns-token" {
		t.Fatalf("with both: %q, %v", got, err)
	}
	webmail := NewStore(f.cfg, xorSealer{}, xorSealer{})
	if err := webmail.Open(ctx, f.rows); err != nil {
		t.Fatal(err)
	}
	if got, _ := webmail.DNSToken(); got == "dns-token" {
		t.Error("the webmail's keys open the DNS token")
	}
	if got, err := webmail.HumanCheckSecret(); err != nil || got != "check-secret" {
		t.Errorf("human check = %q, %v", got, err)
	}
}

// offsetSealer is the admin's keys: what it seals, xorSealer doesn't open.
type offsetSealer struct{ xorSealer }

func (s offsetSealer) Seal(plain, ad []byte) ([]byte, error) {
	return s.xorSealer.Seal(plain, append([]byte("admin:"), ad...))
}

func (s offsetSealer) Open(sealed, ad []byte) ([]byte, error) {
	return s.xorSealer.Open(sealed, append([]byte("admin:"), ad...))
}
