package adminapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// Without a bundled server the domains are the access setting's entries:
// added empty, listed with no mailboxes and no checks, removed; each with its
// web address in force and where it comes from.
func TestListedDomains(t *testing.T) {
	t.Parallel()
	cfg, store, rows := newSettingsStore(t, `webmail: "https://mail.example.net"
servers:
  - domains: ["example.org"]
    imap: {host: "mail.example.org", port: 993, tls: "tls"}
    smtp: {host: "mail.example.org", port: 465, tls: "tls"}
    webmail: "https://webmail.example.org"
`)
	act := &memActivity{}
	h := NewMailAdminHandlers(MailAdmin{
		Auth: &mailAdminAuth{}, Settings: store, Activity: act,
		SignInAt: cfg.SignInAt, Webmail: cfg.WebmailOf, SignInOnlyThere: cfg.SignInOnlyThere,
	})
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req = req.WithContext(api.WithUserContext(req.Context(), auth.User{ID: adminID}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	if code, body := do("GET", "/api/v1/admin/domains", ""); code != 200 || body != "[]\n" && body != "[]" {
		t.Fatalf("GET before = %d %s", code, body)
	}
	for _, d := range []string{"Example.ORG", "example.com"} {
		if code, body := do("POST", "/api/v1/admin/domains", `{"domain":"`+d+`"}`); code != http.StatusCreated {
			t.Fatalf("POST %s = %d %s", d, code, body)
		}
	}
	if code, body := do("POST", "/api/v1/admin/domains", `{"domain":"example.org"}`); code != 400 || !strings.Contains(body, `"field":"domain"`) {
		t.Errorf("POST again = %d %s", code, body)
	}
	if code, body := do("POST", "/api/v1/admin/domains", `{"domain":"not a domain"}`); code != 400 {
		t.Errorf("POST bad = %d %s", code, body)
	}
	code, body := do("GET", "/api/v1/admin/domains", "")
	var got []map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil || code != 200 {
		t.Fatalf("GET = %d %s", code, body)
	}
	base := func(domain, webmail, source, signInAt string, only bool) map[string]any {
		return map[string]any{"domain": domain, "ready": nil, "checkedAt": nil, "checking": false, "mailboxes": float64(0),
			"disabled": false, "catchAll": nil, "signInAt": signInAt, "webmail": webmail, "webmailSource": source, "signInOnlyThere": only}
	}
	want := []map[string]any{
		// The empty entry keeps the file's limit for its domain.
		base("example.org", "https://webmail.example.org", "file", "https://webmail.example.org", true),
		base("example.com", "https://mail.example.net", "server", "", false),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GET = %v\nwant %v", got, want)
	}
	if code, body := do("DELETE", "/api/v1/admin/domains/example.org", ""); code != http.StatusNoContent {
		t.Errorf("DELETE = %d %s", code, body)
	}
	if code, _ := do("DELETE", "/api/v1/admin/domains/example.org", ""); code != http.StatusNotFound {
		t.Errorf("DELETE again = %d", code)
	}
	if v := string(rows.rows["access"].Value); strings.Contains(v, "example.org") || !strings.Contains(v, "example.com") {
		t.Errorf("kept = %s", v)
	}
}
