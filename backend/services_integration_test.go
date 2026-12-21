//go:build integration

package backend

// Auth, the admin app and the webmail as three processes on one database: auth-api, admin-api and
// webmail-api, with the operator file they all read, and each with its own keys and its own user of the database.

import (
	"bytes"
	"context"
	"encoding/json"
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
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
	"github.com/jackc/pgx/v5"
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

// browser is someone's session cookie and an access token.
type browser struct{ session, token string }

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

func TestServices_Integration_ThreeProcesses(t *testing.T) {
	imapHost, imapPort := os.Getenv("EIGENPOST_TEST_IMAP_HOST"), os.Getenv("EIGENPOST_TEST_IMAP_PORT")
	if imapHost == "" {
		t.Skip("set EIGENPOST_TEST_IMAP_HOST to a mail server to sign in at")
	}
	identityClient := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_CLIENT")
	live := moxtest.Real(t)
	authUser, webmailUser, adminUser := moxtest.Unique("auth"), moxtest.Unique("webmail"), moxtest.Unique("admin")
	dropAfter(t, authUser, webmailUser, adminUser)
	database := ownDatabase(t)
	as := func(user string) string {
		u, err := url.Parse(database)
		if err != nil {
			t.Fatal(err)
		}
		u.User = url.UserPassword(user, "a-password")
		return u.String()
	}
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	write("webmail/index.html", "<!doctype html><head></head><body>the webmail</body>")
	write("admin/index.html", "<!doctype html><head></head><body>the admin app</body>")
	write("mox-admin-password", live.AdminPassword)
	operatorFile := fmt.Sprintf(`servers:
  - domains: ["example.com"]
    imap: {host: %[1]q, port: %[2]s, tls: "none"}
    smtp: {host: %[1]q, port: 3025, tls: "none"}
    username: "localpart"
bundled:
  imap: {host: %[3]q, port: %[4]d, tls: "starttls"}
  smtp: {host: %[3]q, port: %[5]d, tls: "starttls"}
  admin: %[6]q
  adminPasswordFile: mox-admin-password
  identity: {url: %[7]q, clientId: %[8]q}
admin: {hosts: ["admin.example.test"]}
webmail: "http://mail.example.test"
`, imapHost, imapPort, live.Host, live.IMAPPort, moxtest.SubmissionPort, live.AdminURL, live.IdentityURL(), identityClient)
	env := append(os.Environ(), "EIGENPOST_DATABASE_URL="+database,
		"EIGENPOST_MASTER_KEY=n5GnWrxpKgbQa+8Yr4ji9sCI3LucCFTRj2IibUNGvOU=", // the dev stack's throwaway key
		"EIGENPOST_KEYSET_FILE="+filepath.Join(dir, "keys", "keyset.json"),
		"EIGENPOST_DATA_DIR="+dir,
		"EIGENPOST_COOKIE_SECURE=false",
		"EIGENPOST_IDENTITY_CLIENT_SECRET="+os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_SECRET"),
		"EIGENPOST_BOOTSTRAP_ADMIN_EMAIL=test@example.com",
		"EIGENPOST_WEB_DIR="+filepath.Join(dir, "webmail"),
		"EIGENPOST_ADMIN_WEB_DIR="+filepath.Join(dir, "admin"),
		"EIGENPOST_CONFIG="+write("eigenpost.yaml", operatorFile))
	if err := os.MkdirAll(filepath.Join(dir, "keys"), 0o700); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-buildvcs=false", "-o", dir+"/",
		"github.com/eigenpost/eigenpost/auth/server/cmd/auth-api", "github.com/eigenpost/eigenpost/admin/server/cmd/admin-api", "github.com/eigenpost/eigenpost/webmail/server/cmd/webmail-api")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the three: %v: %s", err, out)
	}
	migrate := exec.Command(filepath.Join(dir, "webmail-api"), "migrate")
	migrate.Env = append(slices.Clone(env), "EIGENPOST_AUTH_DATABASE_URL="+as(authUser), "EIGENPOST_WEBMAIL_DATABASE_URL="+as(webmailUser), "EIGENPOST_ADMIN_DATABASE_URL="+as(adminUser))
	if out, err := migrate.CombinedOutput(); err != nil {
		t.Fatalf("migrate: %v: %s", err, out)
	}

	// Auth starts last, as it can: the others refuse every sign-in until its key is there.
	authAddress := freeAddress(t)
	env = append(env, "EIGENPOST_AUTH_URL=http://"+authAddress)
	admin := startHalf(t, "admin.example.test", append(slices.Clone(env), "EIGENPOST_DATABASE_URL="+as(adminUser)), filepath.Join(dir, "admin-api"))

	// The webmail has no way to the admin's secrets or auth's, and doesn't start with one.
	write("own/eigenpost.yaml", operatorFile)
	keyset, err := os.ReadFile(filepath.Join(dir, "keys", "keyset.json"))
	if err != nil {
		t.Fatal(err)
	}
	ownKeys, ownFile := "EIGENPOST_KEYSET_FILE="+write("own/keyset.json", string(keyset)), "EIGENPOST_CONFIG="+filepath.Join(dir, "own", "eigenpost.yaml")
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
