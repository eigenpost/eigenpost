package terminal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/installer/server/answers"
	"github.com/eigenpost/eigenpost/installer/server/host"
	"github.com/eigenpost/eigenpost/installer/server/setup"
)

func parse(t *testing.T, args ...string) Options {
	t.Helper()
	o, err := Parse(args)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return o
}

func TestParse(t *testing.T) {
	file := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(file, []byte("from a file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EIGENPOST_ADMIN_PASSWORD_FILE", file)
	t.Setenv("EIGENPOST_DNS_TOKEN", "token")
	t.Setenv("EIGENPOST_DNS_ACCESS_KEY_ID", "key")
	o := parse(t, "--yes", "--json", "--domain=example.com", "--admin", "alice@example.com", "--sign-in", "anyone",
		"--dns", "route53", "--admin-host", "a.example.com", "--admin-host", "b.example.com", "--forward", "x.example.com=http://127.0.0.1:1")
	if !o.Yes || !o.JSON || o.Password != "from a file" || o.SignIn != signInAnyone || !o.New() {
		t.Errorf("options %+v", o)
	}
	a := o.Answers
	if a.Kind != answers.KindMail || a.AdminHost != "a.example.com" || a.DNS.Token != "token" || a.DNS.Fields["accessKeyId"] != "key" {
		t.Errorf("answers %+v, DNS %+v", a, a.DNS)
	}
	if want := []string{"--admin-host", "b.example.com", "--forward", "x.example.com=http://127.0.0.1:1"}; !slices.Equal(o.Engine, want) {
		t.Errorf("for the engine %q, want %q", o.Engine, want)
	}
	if o := parse(t, "--admin-host", "c.example.com"); o.New() {
		t.Error("adding an admin host counts as a new install")
	}
	o = parse(t, "--webmail-host", "w.example.com", "--imap", "imap.example.org", "--smtp", "smtp.example.org:587")
	if o.Answers.Kind != answers.KindWebmail || o.IMAP.Port != 993 || o.IMAP.TLS != "tls" || o.SMTP.Port != 587 || o.SMTP.TLS != "starttls" {
		t.Errorf("webmail only %+v, %+v, %+v", o.Answers, o.IMAP, o.SMTP)
	}
	for option, args := range map[string][]string{
		"--admin-password": {"--admin-password", "x"}, "--domain": {"--domain"}, "--sign-in": {"--sign-in", "all"},
		"--imap": {"--imap", "imap.example.org"}, "--smtp": {"--imap", "a.example", "--smtp", "b.example:mail"},
	} {
		_, err := Parse(args)
		var no *refused
		if !errors.As(err, &no) || no.option != option {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func typed(answers string) *console {
	in := bufio.NewReader(strings.NewReader(answers))
	c := &console{in: in, out: &bytes.Buffer{}}
	c.hidden = c.line
	return c
}

func TestNames(t *testing.T) {
	own := []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	names := func(ask *console, taken bool, args ...string) (*run, error) {
		r := &run{o: parse(t, args...), ask: ask, say: &bytes.Buffer{}}
		err := r.names(own, taken)
		r.end(err)
		return r, err
	}
	for name, c := range map[string]struct {
		args   []string
		taken  bool
		option string // the one missing or refused
	}{
		"nothing given":              {nil, false, "--services"},
		"mail without a domain":      {[]string{"--services", "mail"}, false, "--domain"},
		"webmail without its name":   {[]string{"--services", "webmail"}, false, "--webmail-host"},
		"mail beside a web server":   {[]string{"--domain", "example.com"}, true, "--services"},
		"an administrator elsewhere": {[]string{"--domain", "example.com", "--admin", "alice@example.org"}, false, "--admin"},
		"not a name":                 {[]string{"--domain", "example"}, false, "--domain"},
	} {
		r, err := names(nil, c.taken, c.args...)
		if err == nil || r.report.State != stateInvalid || len(r.report.Problems) != 1 || r.report.Problems[0].Option != c.option {
			t.Errorf("%s: %v, %+v", name, err, r.report)
		}
	}
	r, err := names(nil, false, "--domain", "Example.com", "--admin", "alice@example.com")
	if a := r.o.Answers; err != nil || a.Domain != "example.com" || a.MailHost != "mail.example.com" || a.AdminHost != "admin.example.com" {
		t.Errorf("the usual names: %+v, %v", a, err)
	}
	// Asked: webmail only, a name that can't be, then one that can, and the suggested admin host.
	r, err = names(typed("2\nwebmail\nwebmail.example.com\n\n\n"), true)
	if a := r.o.Answers; err != nil || a.Kind != answers.KindWebmail || a.WebmailHost != "webmail.example.com" || a.AdminHost != "admin.example.com" {
		t.Errorf("asked: %+v, %v", a, err)
	}
	if _, err = names(typed(""), false); !errors.Is(err, errNobody) {
		t.Errorf("nobody answers: %v", err)
	}
}

// fakeSetup is the running setup, at step; it keeps what each step was told.
type fakeSetup struct {
	step    string
	bundled bool
	told    map[string]map[string]any
	refuse  map[string]*refusal
}

func (f *fakeSetup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if f.step == setup.StepDone {
		answer(404, map[string]string{"error": "not_found", "message": "not found"})
		return
	}
	cookie, err := r.Cookie(setup.CookieName)
	in := err == nil && cookie.Value == "session"
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/setup")
	if r.Method == http.MethodGet {
		step := f.step
		if !in {
			step = setup.StepCode
		}
		answer(200, map[string]any{"needed": true, "step": step, "bundled": f.bundled, "passwordMinLength": 8, "domain": nil})
		return
	}
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)
	if path == "/code" && body["code"] == "CODE" && r.Host == "admin.example.com" {
		http.SetCookie(w, &http.Cookie{Name: setup.CookieName, Value: "session", Secure: true})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !in {
		answer(403, refusal{Code: "setup_code_invalid", Message: "wrong code"})
		return
	}
	if no := f.refuse[path]; no != nil {
		delete(f.refuse, path)
		answer(422, no)
		return
	}
	f.told[path] = body
	f.step = map[string]string{"/server": setup.StepAdministrator, "/administrator": setup.StepSignIn, "/sign-in": setup.StepDone}[path]
	answer(200, map[string]any{})
}

// people runs the part after the install against f.
func people(t *testing.T, f *fakeSetup, ask *console, args ...string) (*run, error) {
	t.Helper()
	f.told = map[string]map[string]any{}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "admin-keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := "EIGENPOST_DOMAIN=example.com\nEIGENPOST_MAIL_HOST=mail.example.com\nEIGENPOST_ADMIN_HOSTS=admin.example.com\n"
	for name, body := range map[string]string{".env": env, "admin-keys/setup-code": "CODE\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := httptest.NewServer(f)
	t.Cleanup(s.Close)
	r := &run{h: &host.Host{Dir: dir}, o: parse(t, args...), ask: ask, say: &bytes.Buffer{}, api: s.URL}
	err := r.people(t.Context())
	r.end(err)
	return r, err
}

func TestPeople(t *testing.T) {
	t.Run("every answer given", func(t *testing.T) {
		t.Setenv("EIGENPOST_ADMIN_PASSWORD", "correct horse")
		f := &fakeSetup{step: setup.StepServer, bundled: true}
		r, err := people(t, f, nil, "--admin", "alice@example.com", "--sign-in", "domains")
		if err != nil || r.report.State != stateDone {
			t.Fatalf("%v, %+v", err, r.report)
		}
		if f.told["/server"]["kind"] != setup.ServerBundled || f.told["/administrator"]["password"] != "correct horse" || f.told["/sign-in"]["signIn"] != "domains" {
			t.Errorf("setup was told %v", f.told)
		}
	})
	t.Run("the password is left to the administrator", func(t *testing.T) {
		r, _ := people(t, &fakeSetup{step: setup.StepServer, bundled: true}, nil, "--admin", "alice@example.com", "--sign-in", "anyone")
		want := "https://admin.example.com/setup?admin=alice%40example.com&code=CODE&signin=anyone"
		if r.report.State != stateWaiting || r.report.Link != want {
			t.Errorf("%+v, want the link %s", r.report, want)
		}
	})
	t.Run("a password that is refused", func(t *testing.T) {
		t.Setenv("EIGENPOST_ADMIN_PASSWORD", "password")
		f := &fakeSetup{step: setup.StepAdministrator, refuse: map[string]*refusal{"/administrator": {Code: "password_rejected", Message: "too common"}}}
		r, _ := people(t, f, nil, "--admin", "alice@example.com", "--sign-in", "domains")
		if r.report.State != stateInvalid || len(r.report.Problems) != 1 || r.report.Problems[0] != (problem{"EIGENPOST_ADMIN_PASSWORD", "too common"}) {
			t.Errorf("%+v", r.report)
		}
	})
	t.Run("asked, with a mail server that isn't found", func(t *testing.T) {
		f := &fakeSetup{step: setup.StepServer, refuse: map[string]*refusal{"/server": {Code: "mail_server_unreachable", Which: "imap"}}}
		ask := typed("bob\nbob@example.org\nimap.example.org\nsmtp.example.org:587\nshort\ncorrect horse\n2\n")
		if _, err := people(t, f, ask); err != nil {
			t.Fatal(err)
		}
		if smtp, ok := f.told["/server"]["smtp"].(map[string]any); !ok || smtp["host"] != "smtp.example.org" || smtp["tls"] != "starttls" {
			t.Errorf("the mail server: %v", f.told["/server"])
		}
		if f.told["/administrator"]["address"] != "bob@example.org" || f.told["/administrator"]["password"] != "correct horse" || f.told["/sign-in"]["signIn"] != "anyone" {
			t.Errorf("setup was told %v", f.told)
		}
	})
}

func TestReportJSON(t *testing.T) {
	r := Report{State: stateWaiting, Step: "addresses", Message: "Set these."}
	var b bytes.Buffer
	if err := r.writeJSON(&b); err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"state\": \"waiting\",\n  \"step\": \"addresses\",\n  \"message\": \"Set these.\"\n}\n"; b.String() != want {
		t.Errorf("%s", b.String())
	}
}
