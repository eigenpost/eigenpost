package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/access"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
)

// oneUser finds only the administrator, by the address they sign in with.
type oneUser struct{ address string }

func (u oneUser) GetUser(_ context.Context, id string) (auth.User, error) {
	if id != adminID {
		return auth.User{}, errors.New("no such user")
	}
	return auth.User{ID: id, SignInAddress: &u.address}, nil
}

// bundledYAML names a bundled server, so "own" is a rule.
const bundledYAML = `
bundled:
  imap: {host: "mail.example.com", port: 993, tls: "tls"}
  smtp: {host: "mail.example.com", port: 465, tls: "tls"}
  admin: "http://mail.example.com:1080/admin/"
  adminPasswordFile: /dev/null
`

type accessRig struct {
	handler http.Handler
	rows    *memSettingRows
	act     *memActivity
}

func newAccessRig(t *testing.T, yaml, admin string) accessRig {
	t.Helper()
	cfg, store, rows := newSettingsStore(t, yaml)
	act := &memActivity{}
	bundled := func(domain string) bool { return domain == "example.org" }
	return accessRig{rows: rows, act: act, handler: NewSettingsAdminHandlers(SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: store, Activity: act,
		Users:  oneUser{address: admin},
		Access: &access.Evaluator{Config: cfg, Bundled: bundled},
	})}
}

func (r accessRig) do(t *testing.T, method, body string) (int, map[string]any) {
	t.Helper()
	path := "/api/v1/admin/settings/access"
	if method == http.MethodGet {
		path = "/api/v1/admin/settings"
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(api.WithUserContext(req.Context(), auth.User{ID: adminID}))
	rec := httptest.NewRecorder()
	r.handler.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s: %v in %s", method, err, rec.Body)
	}
	return rec.Code, out
}

// matches is the rules' match values, in order.
func matches(t *testing.T, entry any) []string {
	t.Helper()
	value := entry.(map[string]any)["value"].(map[string]any)
	var out []string
	for _, r := range value["rules"].([]any) {
		out = append(out, r.(map[string]any)["match"].(string))
	}
	return out
}

const services = "service:google,service:microsoft,service:yahoo,service:icloud,service:fastmail,service:zoho,service:aol,service:gmx"

// GET answers the rules in their order, built-in ones filled in. PUT keeps
// them, DELETE goes back to the built-in rules.
func TestSettingsAccessRoundTrip(t *testing.T) {
	t.Parallel()
	r := newAccessRig(t, bundledYAML, "alice@example.org")
	_, all := r.do(t, http.MethodGet, "")
	entry := all["access"].(map[string]any)
	if got := strings.Join(matches(t, entry), ","); got != "own,"+services+",*" || entry["source"] != "default" || entry["fileSet"] != false {
		t.Errorf("built-in rules: %s, source %v, fileSet %v", got, entry["source"], entry["fileSet"])
	}

	code, out := r.do(t, http.MethodPut, `{"rules":[
		{"match":"*","signIn":false,"addAccount":false},
		{"match":"Example.NET","signIn":true,"addAccount":true},
		{"match":"service:google","signIn":false,"addAccount":true},
		{"match":"bob@example.org","signIn":false,"addAccount":false}
	]}`)
	if code != http.StatusOK || out["source"] != "dashboard" {
		t.Fatalf("PUT: %d %v", code, out)
	}
	if got := strings.Join(matches(t, out), ","); got != "own,"+services+",example.net,bob@example.org,*" {
		t.Errorf("PUT answered %s", got)
	}
	if _, kept := r.rows.rows["access"]; !kept || len(r.act.entries) != 1 || r.act.entries[0].Action != "settings.access" {
		t.Errorf("kept %v, activity %+v", kept, r.act.entries)
	}

	code, out = r.do(t, http.MethodDelete, "")
	if code != http.StatusOK || out["source"] != "default" || strings.Join(matches(t, out), ",") != "own,"+services+",*" {
		t.Errorf("DELETE: %d %v", code, out)
	}
}

// Rules that don't pass are refused with the rule at fault, and nothing is
// kept.
func TestSettingsAccessRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, yaml, body, field string
	}{
		{"pattern doesn't parse", bundledYAML, `{"rules":[{"match":"own","signIn":true,"addAccount":true},{"match":"a@b@c","signIn":true,"addAccount":true}]}`, "rules[1]"},
		{"unknown service", bundledYAML, `{"rules":[{"match":"service:hotmail","signIn":true,"addAccount":true}]}`, "rules[0]"},
		{"own without a bundled server", ``, `{"rules":[{"match":"*","signIn":true,"addAccount":true},{"match":"own","signIn":true,"addAccount":true}]}`, "rules[1]"},
		{"everyone as a pattern", bundledYAML, `{"rules":[{"match":"*@*","signIn":true,"addAccount":true}]}`, "rules[0]"},
		{"given twice", bundledYAML, `{"rules":[{"match":"example.com","signIn":true,"addAccount":true},{"match":"Example.COM","signIn":false,"addAccount":true}]}`, "rules[1]"},
		{"built-in given twice", bundledYAML, `{"rules":[{"match":"*","signIn":true,"addAccount":true},{"match":"*","signIn":true,"addAccount":true}]}`, "rules[1]"},
		{"a use left out", bundledYAML, `{"rules":[{"match":"example.com","signIn":true}]}`, "rules[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAccessRig(t, tc.yaml, "alice@example.com")
			code, out := r.do(t, http.MethodPut, tc.body)
			if _, kept := r.rows.rows["access"]; code != http.StatusBadRequest || out["error"] != "invalid_request" || out["field"] != tc.field || kept {
				t.Errorf("%d %v, kept %v; want 400 with %s", code, out, kept, tc.field)
			}
		})
	}
}

// Rules that would refuse sign-in to the administrator saving them are
// refused with the rule that decides, and nothing is kept.
func TestSettingsAccessLocksYouOut(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, admin, body, field string
	}{
		{"allowed by own", "alice@example.org", `{"rules":[{"match":"*","signIn":false,"addAccount":false}]}`, ""},
		{"refused by everything else", "alice@example.com", `{"rules":[{"match":"example.net","signIn":true,"addAccount":true},{"match":"*","signIn":false,"addAccount":false}]}`, "rules[1]"},
		{"refused by own", "alice@example.org", `{"rules":[{"match":"own","signIn":false,"addAccount":true}]}`, "rules[0]"},
		{"own refused beside it", "alice@example.org", `{"rules":[{"match":"own","signIn":true,"addAccount":true},{"match":"*","signIn":true,"addAccount":true},{"match":"example.org","signIn":false,"addAccount":true}]}`, "rules[2]"},
		{"refused by an address", "alice@example.org", `{"rules":[{"match":"alice@example.org","signIn":false,"addAccount":false}]}`, "rules[0]"},
		{"the address beats its domain", "alice@example.com", `{"rules":[{"match":"example.com","signIn":false,"addAccount":false},{"match":"alice@example.com","signIn":true,"addAccount":true}]}`, ""},
		{"a service", "alice@gmail.com", `{"rules":[{"match":"*","signIn":true,"addAccount":true},{"match":"service:google","signIn":false,"addAccount":true}]}`, "rules[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newAccessRig(t, bundledYAML, tc.admin)
			code, out := r.do(t, http.MethodPut, tc.body)
			_, kept := r.rows.rows["access"]
			if tc.field == "" {
				if code != http.StatusOK || !kept {
					t.Errorf("%d %v, kept %v; want 200", code, out, kept)
				}
				return
			}
			if code != http.StatusUnprocessableEntity || out["error"] != "signin_locks_you_out" || out["field"] != tc.field || kept {
				t.Errorf("%d %v, kept %v; want 422 with %s", code, out, kept, tc.field)
			}
		})
	}
}

// A domain's own web address: refused unless https and a host alone; on a
// bundled server its host goes to the mail server's web server before it is
// kept, and goes again when the setting is reset.
func TestSettingsAccessDomainWebmail(t *testing.T) {
	t.Parallel()
	_, store, rows := newSettingsStore(t, bundledYAML)
	var sent [][]string
	var refuse error
	h := NewSettingsAdminHandlers(SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: store, Activity: &memActivity{},
		WebmailHosts: func(_ context.Context, hosts []string) error {
			if refuse != nil {
				return refuse
			}
			sent = append(sent, hosts)
			return nil
		},
	})
	do := func(method, body string) (int, map[string]any) {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/admin/settings/access", strings.NewReader(body))
		req = req.WithContext(api.WithUserContext(req.Context(), auth.User{ID: adminID}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: %v in %s", method, err, rec.Body)
		}
		return rec.Code, out
	}
	domains := func(entries string) string { return `{"rules":[],"domains":[` + entries + `]}` }
	for _, bad := range []string{`"http://x"`, `"https://x/path"`} {
		code, out := do(http.MethodPut, domains(`{"domain":"example.com","webmail":`+bad+`}`))
		if code != http.StatusBadRequest || out["error"] != "invalid_request" || out["field"] != "domains[0].webmail" {
			t.Errorf("webmail %s = %d %v", bad, code, out)
		}
	}
	code, out := do(http.MethodPut, domains(`{"domain":"example.com","webmail":"https://mail.example.com","signInOnlyThere":true},{"domain":"example.net"}`))
	if code != http.StatusOK || len(sent) != 1 || !reflect.DeepEqual(sent[0], []string{"mail.example.com"}) {
		t.Fatalf("PUT = %d %v, hosts sent %v", code, out, sent)
	}
	refuse = &mailadmin.ErrHostInUse{Host: "www.example.net"}
	code, out = do(http.MethodPut, domains(`{"domain":"example.com","webmail":"https://mail.example.com"},{"domain":"example.net","webmail":"https://www.example.net"}`))
	if code != http.StatusConflict || out["error"] != "host_in_use" || out["field"] != "domains[1].webmail" {
		t.Errorf("host in use = %d %v", code, out)
	}
	if strings.Contains(string(rows.rows["access"].Value), "www.example.net") {
		t.Error("a refused host was kept")
	}
	refuse = nil
	if code, _ := do(http.MethodDelete, ""); code != http.StatusOK || len(sent) != 2 || len(sent[1]) != 0 {
		t.Errorf("DELETE = %d, hosts sent %v", code, sent)
	}
}

// An admin host and a domain's web address never share a name: whichever is
// saved second is refused with host_in_use at its own field, nothing kept.
func TestSettingsSharedHostRefused(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name              string
		firstKey, first   string
		secondKey, second string
		field             string
	}{
		{"web address that is an admin host",
			"adminHosts", `{"hosts":["admin.example.com"]}`,
			"access", `{"rules":[],"domains":[{"domain":"example.org"},{"domain":"example.com","webmail":"https://Admin.example.com"}]}`,
			"domains[1].webmail"},
		{"admin host that is a web address",
			"access", `{"rules":[],"domains":[{"domain":"example.com","webmail":"https://mail.example.com"}]}`,
			"adminHosts", `{"hosts":["admin.example.com","Mail.Example.com"]}`,
			"hosts[1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, store, rows := newSettingsStore(t, bundledYAML)
			h := NewSettingsAdminHandlers(SettingsAdmin{Auth: &mailAdminAuth{}, Settings: store, Activity: &memActivity{}})
			put := func(key, body string) (int, map[string]any) {
				req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/"+key, strings.NewReader(body))
				req = req.WithContext(api.WithUserContext(req.Context(), auth.User{ID: adminID}))
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				var out map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
					t.Fatalf("%s: %v in %s", key, err, rec.Body)
				}
				return rec.Code, out
			}
			if code, out := put(tc.firstKey, tc.first); code != http.StatusOK {
				t.Fatalf("first = %d %v", code, out)
			}
			code, out := put(tc.secondKey, tc.second)
			if code != http.StatusConflict || out["error"] != "host_in_use" || out["field"] != tc.field {
				t.Errorf("second = %d %v, want 409 host_in_use at %s", code, out, tc.field)
			}
			if _, kept := rows.rows[tc.secondKey]; kept {
				t.Error("the refused value was kept")
			}
		})
	}
}
