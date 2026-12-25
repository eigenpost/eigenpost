//go:build integration

package backend

// Eigenpost's services as processes of their own on one database: auth-api, admin-api, webmail-api and, on
// a new install, installer-api, with the operator file they all read, and each with its own keys and its own
// user of the database.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
	"github.com/eigenpost/eigenpost/installer/server/setup"
	"github.com/jackc/pgx/v5"
	"github.com/pquerna/otp/totp"
)

// half is one running process.
type half struct {
	t    *testing.T
	base string
	host string // what requests ask for, as a proxy passes it on
}

// startHalf runs program until the test ends, and waits until it answers.
func startHalf(t *testing.T, host string, env []string, program string) half {
	t.Helper()
	return startAt(t, freeAddress(t), host, env, program)
}

// freeAddress is one nothing listens on.
func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	return listener.Addr().String()
}

// startAt is startHalf at a given address.
func startAt(t *testing.T, address, host string, env []string, program string) half {
	t.Helper()
	var log bytes.Buffer
	cmd := exec.Command(program)
	cmd.Env = append(env, "EIGENPOST_ADDR="+address)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	var stop sync.Once
	t.Cleanup(func() {
		stop.Do(func() {
			_ = cmd.Process.Signal(syscall.SIGTERM) // an exited process is reported below
			select {
			case err := <-exited:
				if err != nil {
					t.Errorf("%s stopped with %v", program, err)
				}
			case <-time.After(30 * time.Second):
				t.Errorf("%s didn't stop", program)
				_ = cmd.Process.Kill()
				<-exited
			}
			if strings.Contains(log.String(), "permission denied for") {
				t.Errorf("%s asked the database for what its user may not do", program)
			}
			if t.Failed() {
				t.Logf("%s logged:\n%s", program, log.String())
			}
		})
	})
	h := half{t: t, base: "http://" + address, host: host}
	h.eventually("an answer from "+program, func() bool {
		resp, err := http.Get(h.base + "/healthz")
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	return h
}

func (h half) eventually(what string, done func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("never saw %s", what)
		}
	}
}

// browser is someone's session cookie and an access token, or before anyone has one the setup's cookie.
type browser struct{ session, token, setup string }

// call sends body, url.Values as a multipart form and anything else as JSON, and returns the answer.
func (h half) call(as browser, method, path string, body any) (int, []byte, *http.Response) {
	h.t.Helper()
	var payload io.Reader
	contentType := "application/json"
	if form, ok := body.(url.Values); ok {
		var buf bytes.Buffer
		parts := multipart.NewWriter(&buf)
		for name := range form {
			if err := parts.WriteField(name, form.Get(name)); err != nil {
				h.t.Fatal(err)
			}
		}
		if err := parts.Close(); err != nil {
			h.t.Fatal(err)
		}
		payload, contentType = &buf, parts.FormDataContentType()
	} else if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequest(method, h.base+path, payload)
	if err != nil {
		h.t.Fatal(err)
	}
	req.Host = h.host
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	if as.token != "" {
		req.Header.Set("Authorization", "Bearer "+as.token)
	}
	if as.session != "" {
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: as.session})
	}
	if as.setup != "" {
		req.AddCookie(&http.Cookie{Name: setup.CookieName, Value: as.setup})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(resp.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return resp.StatusCode, answer, resp
}

// must is call, failing the test unless it answers want.
func (h half) must(want int, as browser, method, path string, body any) []byte {
	h.t.Helper()
	status, answer, _ := h.call(as, method, path, body)
	if status != want {
		h.t.Fatalf("%s %s answered %d, want %d: %s", method, path, status, want, answer)
	}
	return answer
}

func (h half) signIn(email, password string) browser {
	h.t.Helper()
	status, answer, resp := h.call(browser{}, "POST", "/api/v1/auth/login", map[string]string{"email": email, "password": password})
	var body struct{ Status, AccessToken string }
	if err := json.Unmarshal(answer, &body); err != nil || status != http.StatusOK || body.Status != "ok" {
		h.t.Fatalf("sign in answered %d (%v): %s", status, err, body.Status)
	}
	p := browser{token: body.AccessToken}
	for _, c := range resp.Cookies() {
		if c.Name == auth.SessionCookieName {
			p.session = c.Value
		}
	}
	if p.session == "" {
		h.t.Fatal("signing in set no session cookie")
	}
	return p
}

// renew is someone with a new access token of the same session.
func (h half) renew(as browser) browser {
	h.t.Helper()
	var body struct{ AccessToken string }
	if err := json.Unmarshal(h.must(http.StatusOK, as, "GET", "/api/v1/auth/session", nil), &body); err != nil {
		h.t.Fatal(err)
	}
	as.token = body.AccessToken
	return as
}

// secondFactor sets an authenticator up for an administrator who just signed in, which nothing else works
// without: at the bundled mail server, or Eigenpost's own for a mailbox elsewhere.
func (h half) secondFactor(as browser) browser {
	h.t.Helper()
	if answer := h.must(http.StatusForbidden, as, "GET", "/api/v1/admin/settings", nil); !strings.Contains(string(answer), "second_factor_setup_required") {
		h.t.Fatalf("an administrator without a second factor: %s", answer)
	}
	code := func(secret string) string {
		code, err := totp.GenerateCode(secret, time.Now())
		if err != nil {
			h.t.Fatal(err)
		}
		return code
	}
	var started struct{ EnrollToken, Secret, ProvisioningURI string }
	status, answer, _ := h.call(as, "POST", "/api/v1/auth/factors/totp", map[string]string{})
	own := status == http.StatusNotFound
	if own {
		answer = h.must(http.StatusOK, as, "POST", "/api/v1/auth/2fa/enroll", map[string]string{})
	} else if status != http.StatusOK {
		h.t.Fatalf("starting an authenticator answered %d: %s", status, answer)
	}
	if err := json.Unmarshal(answer, &started); err != nil {
		h.t.Fatal(err)
	}
	if own {
		uri, err := url.Parse(started.ProvisioningURI)
		if err != nil {
			h.t.Fatal(err)
		}
		h.must(http.StatusOK, as, "POST", "/api/v1/auth/2fa/verify", map[string]string{"code": code(uri.Query().Get("secret"))})
	} else {
		h.must(http.StatusCreated, as, "POST", "/api/v1/auth/factors/totp/finish",
			map[string]string{"enrollToken": started.EnrollToken, "code": code(started.Secret), "name": "Phone"})
	}
	return h.renew(as)
}

// ownDatabase makes an empty database for this test alone and returns its address: changes are
// heard across a whole database, and other packages' tests listen in theirs.
func ownDatabase(t *testing.T) string {
	t.Helper()
	address := os.Getenv("EIGENPOST_TEST_DATABASE_URL")
	if address == "" {
		t.Skip("set EIGENPOST_TEST_DATABASE_URL to a PostgreSQL to run the two halves against")
	}
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, address)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("halves_%d", time.Now().UnixNano())
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop the test's database: %v", err)
		}
		if err := conn.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	u.Path = "/" + name
	return u.String()
}

// dropAfter removes the database's users once the test is over. Called before ownDatabase, it runs after
// the test's database is gone, and with it everything they were given.
func dropAfter(t *testing.T, users ...string) {
	t.Helper()
	t.Cleanup(func() {
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, os.Getenv("EIGENPOST_TEST_DATABASE_URL"))
		if err != nil {
			t.Error(err)
			return
		}
		for _, user := range users {
			if _, err := conn.Exec(ctx, "DROP ROLE IF EXISTS "+user); err != nil {
				t.Errorf("drop the test's database user: %v", err)
			}
		}
		if err := conn.Close(ctx); err != nil {
			t.Error(err)
		}
	})
}

// install is a migrated database, the programs built, and the folder and environment they start with.
type install struct {
	t                                *testing.T
	dir, operatorFile                string
	env                              []string
	database                         string
	authUser, webmailUser, adminUser string
}

// newInstall is one with live as its own mail server; operatorFile begins its operator file.
func newInstall(t *testing.T, live *moxtest.Mox, operatorFile string) install {
	t.Helper()
	in := install{t: t, authUser: moxtest.Unique("auth"), webmailUser: moxtest.Unique("webmail"), adminUser: moxtest.Unique("admin")}
	dropAfter(t, in.authUser, in.webmailUser, in.adminUser)
	in.database, in.dir = ownDatabase(t), t.TempDir()
	in.write("webmail/index.html", "<!doctype html><head></head><body>the webmail</body>")
	in.write("admin/index.html", "<!doctype html><head></head><body>the admin app</body>")
	in.write("setup/index.html", "<!doctype html><head></head><body>setup</body>")
	in.write("mox-admin-password", live.AdminPassword)
	in.operatorFile = operatorFile + fmt.Sprintf(`bundled:
  imap: {host: %[1]q, port: %[2]d, tls: "starttls"}
  smtp: {host: %[1]q, port: %[3]d, tls: "starttls"}
  admin: %[4]q
  adminPasswordFile: mox-admin-password
  identity: {url: %[5]q, clientId: %[6]q}
admin: {hosts: ["admin.example.test"]}
webmail: "http://mail.example.test"
`, live.Host, live.IMAPPort, moxtest.SubmissionPort, live.AdminURL, live.IdentityURL(), os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_CLIENT"))
	in.env = append(os.Environ(), "EIGENPOST_DATABASE_URL="+in.database,
		"EIGENPOST_MASTER_KEY=n5GnWrxpKgbQa+8Yr4ji9sCI3LucCFTRj2IibUNGvOU=", // the dev stack's throwaway key
		"EIGENPOST_KEYSET_FILE="+filepath.Join(in.dir, "keys", "keyset.json"),
		"EIGENPOST_DATA_DIR="+in.dir,
		"EIGENPOST_COOKIE_SECURE=false",
		"EIGENPOST_IDENTITY_CLIENT_SECRET="+os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_SECRET"),
		"EIGENPOST_WEB_DIR="+filepath.Join(in.dir, "webmail"),
		"EIGENPOST_ADMIN_WEB_DIR="+filepath.Join(in.dir, "admin"),
		"EIGENPOST_CONFIG="+in.write("eigenpost.yaml", in.operatorFile))
	if err := os.MkdirAll(filepath.Join(in.dir, "keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", in.dir+"/",
		"github.com/eigenpost/eigenpost/auth/server/cmd/auth-api", "github.com/eigenpost/eigenpost/admin/server/cmd/admin-api",
		"github.com/eigenpost/eigenpost/webmail/server/cmd/webmail-api", "github.com/eigenpost/eigenpost/installer/server/cmd/installer-api")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the services: %v: %s", err, out)
	}
	migrate := exec.Command(filepath.Join(in.dir, "webmail-api"), "migrate")
	migrate.Env = append(slices.Clone(in.env), "EIGENPOST_AUTH_DATABASE_URL="+in.as(in.authUser), "EIGENPOST_WEBMAIL_DATABASE_URL="+in.as(in.webmailUser), "EIGENPOST_ADMIN_DATABASE_URL="+in.as(in.adminUser))
	if out, err := migrate.CombinedOutput(); err != nil {
		t.Fatalf("migrate: %v: %s", err, out)
	}
	return in
}

// as is the database's address for user.
func (in install) as(user string) string {
	in.t.Helper()
	u, err := url.Parse(in.database)
	if err != nil {
		in.t.Fatal(err)
	}
	u.User = url.UserPassword(user, "a-password")
	return u.String()
}

// write puts a file in the install's folder and returns its path.
func (in install) write(name, content string) string {
	in.t.Helper()
	path := filepath.Join(in.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		in.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		in.t.Fatal(err)
	}
	return path
}

// ownCopies are the keyset and the operator file away from the admin's secrets, for auth and the webmail,
// once the keyset is made.
func (in install) ownCopies() (keys, file string) {
	in.t.Helper()
	keyset, err := os.ReadFile(filepath.Join(in.dir, "keys", "keyset.json"))
	if err != nil {
		in.t.Fatal(err)
	}
	return "EIGENPOST_KEYSET_FILE=" + in.write("own/keyset.json", string(keyset)), "EIGENPOST_CONFIG=" + in.write("own/eigenpost.yaml", in.operatorFile)
}

func TestServices_Integration_ThreeProcesses(t *testing.T) {
	imapHost, imapPort := os.Getenv("EIGENPOST_TEST_IMAP_HOST"), os.Getenv("EIGENPOST_TEST_IMAP_PORT")
	if imapHost == "" {
		t.Skip("set EIGENPOST_TEST_IMAP_HOST to a mail server to sign in at")
	}
	live := moxtest.Real(t)
	in := newInstall(t, live, fmt.Sprintf(`servers:
  - domains: ["example.com"]
    imap: {host: %[1]q, port: %[2]s, tls: "none"}
    smtp: {host: %[1]q, port: 3025, tls: "none"}
    username: "localpart"
`, imapHost, imapPort))
	dir, write, as, authUser, webmailUser, adminUser := in.dir, in.write, in.as, in.authUser, in.webmailUser, in.adminUser
	env := append(in.env, "EIGENPOST_BOOTSTRAP_ADMIN_EMAIL=test@example.com")

	// Auth starts last, as it can: the others refuse every sign-in until its key is there.
	authAddress := freeAddress(t)
	env = append(env, "EIGENPOST_AUTH_URL=http://"+authAddress)
	admin := startHalf(t, "admin.example.test", append(slices.Clone(env), "EIGENPOST_DATABASE_URL="+as(adminUser)), filepath.Join(dir, "admin-api"))

	// The webmail has no way to the admin's secrets or auth's, and doesn't start with one.
	ownKeys, ownFile := in.ownCopies()
	for secret, with := range map[string][]string{
		"admin-keyset.json":   {ownFile},
		"mox-admin-password":  {ownKeys},
		"EIGENPOST_DNS_TOKEN": {ownKeys, ownFile, "EIGENPOST_DNS_TOKEN=not-a-token"},
		"access-token-key":    {ownKeys, ownFile, "EIGENPOST_DATA_DIR=" + filepath.Dir(write("elsewhere/access-token-key", "auth's"))},
	} {
		refused := exec.Command(filepath.Join(dir, "webmail-api"))
		refused.Env = append(slices.Clone(env), append(with, "EIGENPOST_ADDR=127.0.0.1:0")...)
		if out, err := refused.CombinedOutput(); err == nil || !strings.Contains(string(out), secret) || !strings.Contains(string(out), "must not") {
			t.Errorf("with the admin's %s the webmail ended with %v: %s", secret, err, out)
		}
	}
	webmail := startHalf(t, "mail.example.test", append(slices.Clone(env), ownKeys, ownFile, "EIGENPOST_DATABASE_URL="+as(webmailUser)), filepath.Join(dir, "webmail-api"))
	if status, answer, _ := webmail.call(browser{}, "GET", "/api/v1/auth/session", nil); status != http.StatusServiceUnavailable {
		t.Errorf("without auth, a session answered %d: %s", status, answer)
	}
	startAt(t, authAddress, "", append(slices.Clone(env), ownKeys, ownFile, "EIGENPOST_DATA_DIR="+filepath.Join(dir, "auth"),
		"EIGENPOST_DATABASE_URL="+as(authUser)), filepath.Join(dir, "auth-api"))

	// Each has its own pages and routes, and not the other's.
	if page := string(webmail.must(http.StatusOK, browser{}, "GET", "/", nil)); !strings.Contains(page, "the webmail") {
		t.Errorf("the webmail's page is %q", page)
	}
	if page := string(admin.must(http.StatusOK, browser{}, "GET", "/", nil)); !strings.Contains(page, "the admin app") {
		t.Errorf("the admin app's page is %q", page)
	}

	// Someone signs in at each, and a session and its token are good only where they were made, whatever
	// the request says of itself.
	email, password := os.Getenv("EIGENPOST_TEST_IMAP_USER")+"@example.com", os.Getenv("EIGENPOST_TEST_IMAP_PASS")
	reader, me := webmail.signIn(email, password), admin.signIn(email, password)
	me = admin.secondFactor(me)
	reader = webmail.renew(reader)
	admin.must(http.StatusOK, me, "GET", "/api/v1/auth/session", nil)
	admin.must(http.StatusOK, me, "GET", "/api/v1/admin/settings", nil)
	webmail.must(http.StatusOK, reader, "GET", "/api/v1/auth/session", nil)
	webmail.must(http.StatusOK, reader, "GET", "/api/v1/signatures", nil)
	webmail.must(http.StatusOK, reader, "GET", "/api/v1/accounts", nil)
	admin.must(http.StatusUnauthorized, reader, "GET", "/api/v1/auth/session", nil)
	admin.must(http.StatusUnauthorized, reader, "GET", "/api/v1/admin/settings", nil)
	webmail.must(http.StatusUnauthorized, me, "GET", "/api/v1/auth/session", nil)
	webmail.must(http.StatusUnauthorized, me, "GET", "/api/v1/signatures", nil)
	for _, wrong := range []struct {
		half
		as   browser
		path string
	}{{webmail, reader, "/api/v1/admin/settings"}, {webmail, reader, "/api/v1/setup"}, {admin, me, "/api/v1/signatures"}} {
		if status, answer, resp := wrong.call(wrong.as, "GET", wrong.path, nil); status == http.StatusOK && strings.Contains(resp.Header.Get("Content-Type"), "json") {
			t.Errorf("GET %s answered at %s: %s", wrong.path, wrong.host, answer)
		}
	}

	// A mailbox made in the admin app signs in at the webmail, which hears of its domain and reads it
	// from the mail server with the key the admin made for it.
	domain := moxtest.Unique("halves") + ".example.org"
	bob, password2 := "bob@"+domain, "Bob-password-1"
	admin.must(http.StatusCreated, me, "POST", "/api/v1/admin/domains", map[string]string{"domain": domain})
	admin.must(http.StatusNoContent, me, "PUT", "/api/v1/admin/domains/"+domain+"/second-factor", map[string]bool{"required": false})
	admin.must(http.StatusCreated, me, "POST", "/api/v1/admin/mailboxes", map[string]string{"address": bob, "password": password2})
	webmail.eventually("the new mailbox signed in", func() bool {
		status, _, _ := webmail.call(browser{}, "POST", "/api/v1/auth/login", map[string]string{"email": bob, "password": password2})
		return status == http.StatusOK
	})
	// Bob proves who he is to auth, and the webmail makes him one app password for it.
	bobHere := webmail.signIn(bob, password2)
	var accounts struct{ Accounts []struct{ ID string } }
	if err := json.Unmarshal(webmail.must(http.StatusOK, bobHere, "GET", "/api/v1/accounts", nil), &accounts); err != nil || len(accounts.Accounts) != 1 {
		t.Fatalf("bob's accounts: %+v, %v", accounts, err)
	}
	var proof struct{ Grant string }
	if err := json.Unmarshal(webmail.must(http.StatusOK, bobHere, "POST", "/api/v1/auth/verify",
		map[string]string{"action": "app_password", "method": "password", "secret": password2}), &proof); err != nil {
		t.Fatal(err)
	}
	appPasswords, phone := "/api/v1/accounts/"+accounts.Accounts[0].ID+"/app-passwords", map[string]string{"grant": proof.Grant, "name": "Phone", "scope": "mail"}
	webmail.must(http.StatusCreated, bobHere, "POST", appPasswords, phone)
	if status, answer, _ := webmail.call(bobHere, "POST", appPasswords, phone); status/100 != 4 {
		t.Errorf("a proof used twice answered %d: %s", status, answer)
	}
	admin.must(http.StatusNoContent, me, "DELETE", "/api/v1/admin/mailboxes/"+bob, map[string]string{"confirm": bob})
	admin.must(http.StatusNoContent, me, "DELETE", "/api/v1/admin/domains/"+domain, nil)

	// A brand and a setting saved in the admin app are in force in the webmail at once.
	var made struct{ ID string }
	if err := json.Unmarshal(admin.must(http.StatusCreated, me, "POST", "/api/v1/admin/brands", url.Values{"name": {"Two Halves"}}), &made); err != nil || made.ID == "" {
		t.Fatalf("the brand made has no id: %v", err)
	}
	admin.must(http.StatusOK, me, "PUT", "/api/v1/admin/brands/"+made.ID+"/assignments", map[string]any{"hosts": []string{webmail.host}, "domains": []string{}, "users": []string{}})
	webmail.eventually("the brand in the webmail", func() bool {
		return strings.Contains(string(webmail.must(http.StatusOK, browser{}, "GET", "/brand.js", nil)), "Two Halves")
	})
	const assistants = "/.well-known/oauth-protected-resource"
	webmail.must(http.StatusOK, browser{}, "GET", assistants, nil)
	admin.must(http.StatusOK, me, "PUT", "/api/v1/admin/settings/assistants", map[string]bool{"enabled": false})
	webmail.eventually("assistants off in the webmail", func() bool {
		status, _, _ := webmail.call(browser{}, "GET", assistants, nil)
		return status == http.StatusNotFound
	})

	// Signing out ends that session, and leaves the one at the other app.
	if status, answer, _ := admin.call(me, "POST", "/api/v1/auth/logout", nil); status/100 != 2 {
		t.Fatalf("sign out answered %d: %s", status, answer)
	}
	admin.must(http.StatusUnauthorized, me, "GET", "/api/v1/auth/session", nil)
	webmail.must(http.StatusOK, reader, "GET", "/api/v1/auth/session", nil)
}

// A new install: setup answers at the admin app's address, while the admin app waits, and once the last step
// is done it stops and the admin app takes the address over, for the administrator just made.
func TestServices_Integration_Setup(t *testing.T) {
	live := moxtest.Real(t)
	in := newInstall(t, live, "")
	domain := moxtest.Unique("setup") + ".example.org"
	giveDomain(t, live, domain)
	address, authAddress := freeAddress(t), freeAddress(t)
	env := append(slices.Clone(in.env), "EIGENPOST_AUTH_URL=http://"+authAddress, "EIGENPOST_DATABASE_URL="+in.as(in.adminUser))

	// The admin app first, so that only its waiting keeps it off the address.
	var waiting bytes.Buffer
	admin := exec.Command(filepath.Join(in.dir, "admin-api"))
	admin.Env = append(slices.Clone(env), "EIGENPOST_ADDR="+address)
	admin.Stdout, admin.Stderr = &waiting, &waiting
	if err := admin.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = admin.Process.Signal(syscall.SIGTERM) // how it ended is reported below
		if err := admin.Wait(); err != nil {
			t.Errorf("the admin app stopped with %v", err)
		}
		if t.Failed() {
			t.Logf("the admin app logged:\n%s", waiting.String())
		}
	})
	setupEnv := append(slices.Clone(env), "EIGENPOST_ADMIN_WEB_DIR="+filepath.Join(in.dir, "setup"))
	page := startAt(t, address, "admin.example.test", setupEnv, filepath.Join(in.dir, "installer-api"))
	ownKeys, ownFile := in.ownCopies()
	startAt(t, authAddress, "", append(slices.Clone(in.env), ownKeys, ownFile, "EIGENPOST_DATA_DIR="+filepath.Join(in.dir, "auth"), "EIGENPOST_DATABASE_URL="+in.as(in.authUser)), filepath.Join(in.dir, "auth-api"))
	if body := string(page.must(http.StatusOK, browser{}, "GET", "/setup", nil)); !strings.Contains(body, "setup") {
		t.Fatalf("setup's page is %q", body)
	}

	code, err := os.ReadFile(filepath.Join(in.dir, "setup-code"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, answer := page.call(browser{}, "POST", "/api/v1/setup/code", map[string]string{"code": strings.TrimSpace(string(code))})
	if len(answer.Cookies()) != 1 {
		t.Fatalf("the code answered %d without a cookie", answer.StatusCode)
	}
	withCode := browser{setup: answer.Cookies()[0].Value}
	const password = "Alice-password-1"
	alice := "alice@" + domain
	page.must(http.StatusForbidden, browser{}, "POST", "/api/v1/setup/server", map[string]string{"kind": "bundled"})
	page.must(http.StatusOK, withCode, "POST", "/api/v1/setup/server", map[string]string{"kind": "bundled"})
	page.must(http.StatusNoContent, withCode, "POST", "/api/v1/setup/administrator", map[string]string{"address": alice, "password": password})
	if where := string(page.must(http.StatusOK, withCode, "POST", "/api/v1/setup/sign-in", map[string]string{"signIn": "domains"})); !strings.Contains(where, "admin.example.test") {
		t.Errorf("setup ended with %s", where)
	}

	page.eventually("the admin app at setup's address", func() bool {
		// Between the two nothing listens there.
		req, err := http.NewRequest("GET", page.base+"/", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = page.host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return err == nil && resp.StatusCode == http.StatusOK && strings.Contains(string(body), "the admin app")
	})
	page.must(http.StatusNotFound, browser{}, "GET", "/api/v1/setup", nil)
	page.must(http.StatusOK, page.secondFactor(page.signIn(alice, password)), "GET", "/api/v1/admin/settings", nil)
	if _, err := os.Stat(filepath.Join(in.dir, "setup-code")); !os.IsNotExist(err) {
		t.Errorf("the code's file outlived setup: %v", err)
	}
	// Run again, as every start of an install does, it has nothing to do.
	again := exec.Command(filepath.Join(in.dir, "installer-api"))
	again.Env = append(setupEnv, "EIGENPOST_ADDR="+address)
	if out, err := again.CombinedOutput(); err != nil || !strings.Contains(string(out), "setup is done") {
		t.Errorf("setup after setup ended with %v: %s", err, out)
	}
}

// giveDomain gives live domain, as the install script does before setup, and takes it and its mailboxes away
// after the test.
func giveDomain(t *testing.T, live *moxtest.Mox, domain string) {
	t.Helper()
	admin, err := mailadmin.NewMox(live.AdminURL, live.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	postmaster := "postmaster@" + domain
	if err := admin.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetDomainSecondFactor(ctx, domain, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// In the order mox allows: what delivers to a mailbox, the mailboxes, the domain, then the postmaster,
		// which takes the domain's reports until the domain goes.
		localparts, aliases, err := admin.DomainLocalparts(ctx, domain)
		if err != nil {
			t.Error(err)
			return
		}
		for alias := range aliases {
			err = errors.Join(err, admin.AliasRemove(ctx, alias, domain))
		}
		for localpart, account := range localparts {
			if account != postmaster {
				err = errors.Join(err, admin.AccountRemove(ctx, account))
			} else if localpart == "postmaster" {
				err = errors.Join(err, admin.AddressRemove(ctx, postmaster))
			}
		}
		if err := errors.Join(err, admin.DomainRemove(ctx, domain), admin.AccountRemove(ctx, postmaster)); err != nil {
			t.Errorf("clean up %s: %v", domain, err)
		}
	})
}
