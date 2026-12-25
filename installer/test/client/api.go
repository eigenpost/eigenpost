package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The webmail's session cookie.
const sessionCookie = "eigenpost_session"

// apiClient keeps cookies across the calls of one command, as a browser does: setup's code cookie.
var apiClient *http.Client

func webmail() *http.Client {
	if apiClient == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			fail("%v", err)
		}
		apiClient = &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig("")}, Jar: jar}
	}
	return apiClient
}

// answer is the API's answer: its status, its body as sent and decoded (JSON, a string when an error's
// body is not JSON, nil when empty) and the cookies it set.
type answer struct {
	status  int
	raw     []byte
	body    any
	cookies []*http.Cookie
}

func (a answer) String() string { return fmt.Sprintf("%d %s", a.status, a.raw) }

// api calls the webmail's API at https://$WEBMAIL_HOST, or $WEBMAIL_BASE when set.
func api(method, path, token string, body any) answer {
	base := os.Getenv("WEBMAIL_BASE")
	if base == "" {
		base = "https://" + env("WEBMAIL_HOST")
	}
	var data io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			fail("%s %s: %v", method, path, err)
		}
		data = bytes.NewReader(encoded)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, base+path, data)
	if err != nil {
		fail("%s %s: %v", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := webmail().Do(req)
	if err != nil {
		fail("%s %s: %v", method, path, err)
	}
	a := answer{status: resp.StatusCode, cookies: resp.Cookies()}
	if a.raw, err = readBody(resp); err != nil {
		fail("%s %s: %v", method, path, err)
	}
	if len(a.raw) > 0 {
		dec := json.NewDecoder(bytes.NewReader(a.raw))
		dec.UseNumber()
		if err := dec.Decode(&a.body); err != nil {
			if ok2xx(a.status) {
				fail("%s %s: %d %v", method, path, a.status, err)
			}
			a.body = string(a.raw)
		}
	}
	return a
}

// get is the value at key of a JSON object, nil when v is not one.
func get(v any, key string) any {
	m, _ := v.(map[string]any)
	return m[key]
}

// field is the JSON at key of the object raw as the server sent it, for printing in its own order.
func field(raw []byte, key string) json.RawMessage {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		fail("%s: %v", raw, err)
	}
	return m[key]
}

// str is v when it is a string.
func str(what string, v any) string {
	s, ok := v.(string)
	if !ok {
		fail("%s: %v is not a string", what, v)
	}
	return s
}

// truthy is whether v counts as set: not null, false, zero or empty.
func truthy(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			fail("%v", err)
		}
		return f != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

// require fails unless the answer has the status and, when given, the error code.
func require(what string, a answer, status int, code string) answer {
	if a.status != status || (code != "" && get(a.body, "error") != code) {
		wanted := fmt.Sprint(status)
		if code != "" {
			wanted += " " + code
		}
		fail("%s: want %s, got %s", what, wanted, a)
	}
	return a
}

// signIn signs in and returns the session's cookie, with the person's authenticator where they have
// one. An administrator without one sets it up first, as the webmail asks of them.
func signIn(email, password string) string {
	a := api("POST", "/api/v1/auth/login", "", map[string]string{"email": email, "password": password})
	if get(a.body, "status") == "two_factor_required" {
		pending, secret := get(a.body, "pendingLoginToken"), loadAuthenticator(email)
		// The mail server takes a code once: signing in again needs the next one.
		for deadline := time.Now().Add(70 * time.Second); ; time.Sleep(5 * time.Second) {
			a = api("POST", "/api/v1/auth/login/2fa", "", map[string]any{"pendingLoginToken": pending, "code": totp(secret)})
			if a.status != 401 || past(deadline) {
				break
			}
		}
	}
	if a.status != 200 || get(a.body, "status") != "ok" {
		fail("login %s: %s", email, a)
	}
	if get(a.body, "setupRequired") == true {
		setUpAuthenticator(email, str("accessToken", get(a.body, "accessToken")))
	}
	for _, cookie := range a.cookies {
		if cookie.Name == sessionCookie {
			return cookie.Value
		}
	}
	fail("login %s: no %s cookie", email, sessionCookie)
	return ""
}

// setUpAuthenticator adds an authenticator for someone who may do nothing else yet: at the bundled
// mail server, or Eigenpost's own for a mailbox elsewhere.
func setUpAuthenticator(email, token string) {
	require("the admin API before a second factor", api("GET", "/api/v1/admin/mailboxes?domain=example.com", token, nil), 403, "second_factor_setup_required")
	a := api("POST", "/api/v1/auth/factors/totp", token, map[string]string{})
	if a.status == 404 {
		a = require("two-factor", api("POST", "/api/v1/auth/2fa/enroll", token, map[string]string{}), 200, "")
		uri, err := url.Parse(str("provisioningUri", get(a.body, "provisioningUri")))
		if err != nil {
			fail("provisioningUri: %v", err)
		}
		secret := uri.Query().Get("secret")
		require("the authenticator's code", api("POST", "/api/v1/auth/2fa/verify", token, map[string]string{"code": totp(secret)}), 200, "")
		saveAuthenticator(email, secret)
		return
	}
	require("an authenticator", a, 200, "")
	secret := str("secret", get(a.body, "secret"))
	require("the authenticator's code", api("POST", "/api/v1/auth/factors/totp/finish", token,
		map[string]any{"enrollToken": get(a.body, "enrollToken"), "code": totp(secret), "name": "Phone"}), 201, "")
	saveAuthenticator(email, secret)
}

// authenticatorFile keeps email's secret at the install that serves WEBMAIL_HOST, between commands.
func authenticatorFile(email string) string {
	addresses, err := net.LookupHost(env("WEBMAIL_HOST"))
	if err != nil {
		fail("%v", err)
	}
	return "/tmp/authenticator-" + email + "-" + addresses[0]
}

func saveAuthenticator(email, secret string) {
	if err := os.WriteFile(authenticatorFile(email), []byte(secret), 0o600); err != nil {
		fail("%v", err)
	}
}

func loadAuthenticator(email string) string {
	secret, err := os.ReadFile(authenticatorFile(email))
	if err != nil {
		fail("%s is asked for a second factor this client never set up: %v", email, err)
	}
	return string(secret)
}

// totp is the authenticator code of now (RFC 6238: SHA-1, 30 seconds, 6 digits).
func totp(secret string) string {
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(secret, "="))
	if err != nil {
		fail("the authenticator's secret: %v", err)
	}
	mac := hmac.New(sha1.New, key)
	mac.Write(binary.BigEndian.AppendUint64(nil, uint64(time.Now().Unix()/30)))
	sum := mac.Sum(nil)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(sum[sum[19]&15:])&0x7fffffff%1_000_000)
}

func cmdLogin(args []string) {
	want(args, 2)
	fmt.Println(sessionToken(signIn(args[0], args[1])))
}

func cmdLoginCookie(args []string) {
	want(args, 2)
	fmt.Println(signIn(args[0], args[1]))
}

func cmdRenew(args []string) {
	want(args, 1)
	fmt.Println(sessionToken(args[0]))
}

// sessionToken is an access token of the session the cookie names, which must still be signed in.
func sessionToken(cookie string) string {
	// Straight in the header: this client runs anew for every command, so its cookie jar is empty.
	req, err := http.NewRequest("GET", "https://"+env("WEBMAIL_HOST")+"/api/v1/auth/session", nil)
	if err != nil {
		fail("session: %v", err)
	}
	req.Header.Set("Cookie", sessionCookie+"="+cookie)
	resp, err := newHTTP("", 30*time.Second, true).Do(req)
	if err != nil {
		fail("session: %v", err)
	}
	raw, err := readBody(resp)
	if err != nil {
		fail("session: %v", err)
	}
	if !ok2xx(resp.StatusCode) {
		fail("session: %d %s", resp.StatusCode, raw)
	}
	var body struct{ AccessToken *string }
	if err := json.Unmarshal(raw, &body); err != nil || body.AccessToken == nil {
		fail("session: %s %v", raw, err)
	}
	return *body.AccessToken
}

func cmdLoginRefused(args []string) {
	want(args, 2)
	email, host := args[0], env("WEBMAIL_HOST")
	a := api("POST", "/api/v1/auth/login", "", map[string]string{"email": email, "password": args[1]})
	if a.status != 403 || get(a.body, "error") != "administrator_required" {
		fail("login %s at %s: want 403 administrator_required, got %s", email, host, a)
	}
	fmt.Printf("%s refused at %s: 403 administrator_required\n", email, host)
}

func cmdAddMailbox(args []string) {
	want(args, 3)
	token, address, password := args[0], args[1], args[2]
	a := api("POST", "/api/v1/admin/mailboxes", token, map[string]string{"address": address, "password": password})
	if a.status != 201 {
		fail("add mailbox %s: %s", address, a)
	}
	fmt.Println(jsonText(a.raw))
}

func cmdMailboxes(args []string) {
	want(args, 2)
	token, domain := args[0], args[1]
	a := api("GET", "/api/v1/admin/mailboxes?domain="+domain, token, nil)
	if a.status != 200 {
		fail("list mailboxes %s: %s", domain, a)
	}
	list, _ := a.body.([]any)
	for _, mailbox := range list {
		fmt.Println(str("address", get(mailbox, "address")))
	}
}

func accounts(token string) []any {
	list, ok := get(require("GET accounts", api("GET", "/api/v1/accounts", token, nil), 200, "").body, "accounts").([]any)
	if !ok || len(list) == 0 {
		fail("GET accounts: no accounts")
	}
	return list
}

func accountOf(token, address string) any {
	list := accounts(token)
	var names []any
	for _, account := range list {
		if get(account, "imapUsername") == address || get(account, "address") == address {
			return account
		}
		names = append(names, get(account, "imapUsername"))
	}
	fail("no account %s among %v", address, names)
	return nil
}

// accountID is the id of the token's first account, for the API's paths.
func accountID(account any) string { return fmt.Sprint(get(account, "id")) }

func cmdAccountOpens(args []string) {
	want(args, 2)
	token, address := args[0], args[1]
	id := accountID(accountOf(token, address))
	folders := require("GET "+address+"'s folders", api("GET", "/api/v1/accounts/"+id+"/folders", token, nil), 200, "")
	if !bytes.Contains(folders.raw, []byte("INBOX")) {
		fail("%s's folders have no INBOX: %s", address, folders.raw)
	}
	if status := get(accountOf(token, address), "credentialStatus"); status != "ok" {
		fail("%s's credentialStatus: %v", address, status)
	}
	fmt.Printf("%s: folders listed with its stored password; credentialStatus ok\n", address)
}

func cmdWebmailSend(args []string) {
	want(args, 4)
	token, sender, to, subject := args[0], args[1], args[2], args[3]
	id := accountID(accountOf(token, sender))
	message := map[string]any{"from": sender, "to": []string{to}, "subject": subject, "textBody": subject}
	body := require("send as "+sender, api("POST", "/api/v1/accounts/"+id+"/messages", token, message), 200, "").body
	accepted, _ := get(body, "accepted").([]any)
	if len(accepted) != 1 || accepted[0] != to || truthy(get(body, "sentCopyError")) {
		fail("send as %s: %v", sender, body)
	}
	fmt.Printf("sent through the webmail as %s: %s\n", sender, subject)
}

func setupState() answer {
	return require("GET /api/v1/setup", api("GET", "/api/v1/setup", "", nil), 200, "")
}

func cmdSetupRefused(args []string) {
	want(args, 0)
	state := setupState()
	if get(state.body, "needed") != true || get(state.body, "step") != "code" || get(state.body, "bundled") != true {
		fail("setup before the code: %s", state.raw)
	}
	require("server without the code", api("POST", "/api/v1/setup/server", "", map[string]string{"kind": "bundled"}),
		403, "setup_code_invalid")
	require("administrator without the code",
		api("POST", "/api/v1/setup/administrator", "", map[string]string{"address": "x@example.com", "password": "x"}),
		403, "setup_code_invalid")
	require("a wrong code", api("POST", "/api/v1/setup/code", "", map[string]string{"code": "AAAA-AAAA-AAAA-AAAA-AAAA-AAAA"}),
		403, "setup_code_invalid")
	require("sign-in without the code", api("POST", "/api/v1/setup/sign-in", "", map[string]string{"signIn": "domains"}),
		403, "setup_code_invalid")
	fmt.Println("setup open at step code; every step and a wrong code refused with 403 setup_code_invalid")
}

func cmdSetup(args []string) {
	choice, bundled := map[string]any{"kind": "bundled"}, true
	if len(args) == 4 {
		choice, bundled = map[string]any{
			"kind": "existing",
			"imap": map[string]any{"host": args[3], "port": 993, "tls": "tls"},
			"smtp": map[string]any{"host": args[3], "port": 465, "tls": "tls"},
		}, false
		args = args[:3]
	}
	want(args, 3)
	code, address, password := args[0], args[1], args[2]
	// As the page takes it from ?code=: case and dashes don't matter.
	require("the code", api("POST", "/api/v1/setup/code", "", map[string]string{"code": strings.ToLower(code)}), 204, "")
	if state := setupState(); get(state.body, "step") != "server" || get(state.body, "bundled") != bundled {
		fail("after the code: %s", state.raw)
	}
	server := require("the mail server", api("POST", "/api/v1/setup/server", "", choice), 200, "")
	fmt.Fprintf(os.Stderr, "server: %s\n", jsonText(server.raw))
	require("the first administrator",
		api("POST", "/api/v1/setup/administrator", "", map[string]string{"address": address, "password": password}), 204, "")
	if state := setupState(); get(state.body, "step") != "signin" {
		fail("after the first administrator: %s", state.raw)
	}
	where := require("who can sign in", api("POST", "/api/v1/setup/sign-in", "", map[string]string{"signIn": "domains"}), 200, "")
	if admin, _ := get(where.body, "admin").(string); !strings.HasPrefix(admin, "https://"+env("WEBMAIL_HOST")) {
		fail("the admin app after setup: %s", where.raw)
	}
	// The admin app has no such path. Between the two the web server has nothing to pass on to.
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
		a := api("GET", "/api/v1/setup", "", nil)
		if a.status == 404 {
			break
		}
		if time.Now().After(deadline) {
			fail("a minute after setup, GET /api/v1/setup still answers %s", a)
		}
	}
	fmt.Println("set up; the admin app answers in setup's place")
}

func cmdPutSetting(args []string) {
	want(args, 3)
	token, key, value := args[0], args[1], args[2]
	a := require("PUT settings/"+key, api("PUT", "/api/v1/admin/settings/"+key, token, json.RawMessage(value)), 200, "")
	if get(a.body, "source") != "dashboard" {
		fail("settings/%s: %s", key, a.raw)
	}
	fmt.Printf("%s: %s\n", key, jsonText(field(a.raw, "value")))
}

func cmdSetFilters(args []string) {
	want(args, 2)
	token, rules := args[0], args[1]
	id := accountID(accounts(token)[0])
	a := require("PUT filters", api("PUT", "/api/v1/accounts/"+id+"/filters", token, json.RawMessage(rules)), 200, "")
	if !truthy(get(a.body, "active")) {
		a = require("activate filters", api("POST", "/api/v1/accounts/"+id+"/filters/activate", token, nil), 200, "")
	}
	if !truthy(get(a.body, "active")) {
		fail("filters not active: %s", a.raw)
	}
	list, _ := get(a.body, "rules").([]any)
	var names []string
	for _, rule := range list {
		names = append(names, strconv.Quote(str("name", get(rule, "name"))))
	}
	fmt.Printf("filters saved and active: [%s]\n", strings.Join(names, ", "))
}

func cmdSetAutoReply(args []string) {
	want(args, 2)
	token, value := args[0], args[1]
	id := accountID(accounts(token)[0])
	a := require("PUT auto-reply", api("PUT", "/api/v1/accounts/"+id+"/auto-reply", token, json.RawMessage(value)), 200, "")
	fmt.Printf("auto-reply: on=%s subject=%s\n", jsonText(field(a.raw, "on")), jsonText(field(a.raw, "subject")))
}

func cmdFiltersAvailable(args []string) {
	want(args, 1)
	token := args[0]
	a := require("GET accounts", api("GET", "/api/v1/accounts", token, nil), 200, "")
	var raw struct {
		Accounts []struct{ Features json.RawMessage }
	}
	if err := json.Unmarshal(a.raw, &raw); err != nil || len(raw.Accounts) == 0 {
		fail("GET accounts: %s %v", a.raw, err)
	}
	list, _ := get(a.body, "accounts").([]any)
	if len(list) == 0 {
		fail("GET accounts: no accounts")
	}
	account := list[0]
	features, _ := get(account, "features").(map[string]any)
	shown := jsonText(raw.Accounts[0].Features)
	if len(features) != 2 || features["filters"] != true || features["autoReply"] != true {
		fail("features: %s", shown)
	}
	require("GET filters", api("GET", "/api/v1/accounts/"+accountID(account)+"/filters", token, nil), 200, "")
	fmt.Printf("filters and auto-reply offered: %s\n", shown)
}

// event is one of the webmail's live events; an error's data is its message.
type event struct {
	name string
	data []byte
}

// watchEvents reads the webmail's live events for folder into events; a "connected" first.
func watchEvents(token, account, folder string, events chan<- event) {
	u := "https://" + env("WEBMAIL_HOST") + "/api/v1/accounts/" + account + "/events?folder=" + folder
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		events <- event{"error", []byte(err.Error())}
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := webmail().Do(req)
	if err != nil {
		events <- event{"error", []byte(err.Error())}
		return
	}
	if !ok2xx(resp.StatusCode) {
		events <- event{"error", []byte("HTTP Error " + resp.Status)}
		return
	}
	r := bufio.NewReader(resp.Body)
	name := ""
	for {
		line, err := r.ReadString('\n')
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			events <- event{"error", []byte(err.Error())}
			return
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == ": connected":
			events <- event{"connected", nil}
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && name != "":
			data := []byte(strings.TrimPrefix(line, "data: "))
			if !json.Valid(data) {
				events <- event{"error", []byte("not JSON: " + line)}
				return
			}
			events <- event{name, data}
			name = ""
		}
	}
}

// nextEvent is the next event named in wanted before until, or nil.
func nextEvent(events <-chan event, until time.Time, wanted ...string) *event {
	for {
		left := time.Until(until)
		if left <= 0 {
			return nil
		}
		select {
		case e := <-events:
			if e.name == "error" {
				fail("live events: %s", e.data)
			}
			if contains(wanted, e.name) {
				return &e
			}
		case <-time.After(left):
			return nil
		}
	}
}

func cmdFilterDelivery(args []string) {
	want(args, 9)
	token, user, password, folder := args[0], args[1], args[2], args[3]
	senderHost, sender, senderPassword, filtered, plain := args[4], args[5], args[6], args[7], args[8]
	host := env("WEBMAIL_HOST")
	account := accountID(accounts(token)[0])
	events := make(chan event, 64)
	go watchEvents(token, account, "INBOX", events)
	if nextEvent(events, time.Now().Add(60*time.Second), "connected") == nil {
		fail("the inbox's live events did not connect")
	}

	send(senderHost, sender, senderPassword, user, filtered)
	deadline := time.Now().Add(waitSeconds * time.Second)
	for !contains(subjects(host, user, password, folder), filtered) {
		if past(deadline) {
			fail("%s did not reach %s within %ds", strconv.Quote(filtered), folder, waitSeconds)
		}
		time.Sleep(poll)
	}
	fmt.Printf("%s has %s in %s\n", user, strconv.Quote(filtered), folder)
	// The webmail watches the inbox with IMAP IDLE, which mox answers as a message is delivered, and
	// batches what it hears for a third of a second: a message in the inbox would show within a second
	// or two. The plain message below shows how long one takes; this waits several times that.
	const quiet = 6
	if e := nextEvent(events, time.Now().Add(quiet*time.Second), "new"); e != nil {
		fail("a new mail event for the inbox while the message was filed in %s: (%s, %s)", folder, strconv.Quote(e.name), jsonText(e.data))
	}
	if contains(subjects(host, user, password, "INBOX"), filtered) {
		fail("%s is in the inbox too", strconv.Quote(filtered))
	}
	fmt.Printf("no new mail event for the inbox in %ds, and %s is not in it\n", quiet, strconv.Quote(filtered))

	// The watch works: a message the filters don't touch raises one.
	send(senderHost, sender, senderPassword, user, plain)
	sent := time.Now()
	e := nextEvent(events, time.Now().Add(waitSeconds*time.Second), "new")
	if e == nil {
		fail("no new mail event for %s within %ds", strconv.Quote(plain), waitSeconds)
	}
	took := time.Since(sent).Seconds()
	if !contains(subjects(host, user, password, "INBOX"), plain) {
		fail("%s is not in the inbox", strconv.Quote(plain))
	}
	fmt.Printf("%s arrived in the inbox with a new mail event %.1fs after it was sent, its delivery included: %s\n",
		strconv.Quote(plain), took, jsonText(e.data))
}

func cmdOrderCertificate(args []string) {
	if len(args) < 3 {
		fail("order-certificate TOKEN HOST NAME...")
	}
	token, host, names := args[0], args[1], args[2:]
	require("POST certificates", api("POST", "/api/v1/admin/certificates", token, map[string]any{"names": names}), 202, "")
	deadline := time.Now().Add(waitSeconds * time.Second)
	for {
		list, _ := require("GET certificates", api("GET", "/api/v1/admin/certificates", token, nil), 200, "").body.([]any)
		for _, c := range list {
			if fmt.Sprint(get(c, "names")) == fmt.Sprint(names) && truthy(get(c, "lastError")) {
				fail("certificate for %v: %v", names, get(c, "lastError"))
			}
		}
		served, err := servedNames(host)
		if err == nil && !slices.ContainsFunc(names, func(n string) bool { return !slices.Contains(served, n) }) {
			fmt.Printf("https://%s serves the certificate for %s\n", host, strings.Join(served, ", "))
			return
		}
		if past(deadline) {
			fail("https://%s does not serve a certificate for %v: it serves %v (%v)", host, names, served, err)
		}
		time.Sleep(poll)
	}
}

// servedNames is the names of the certificate host serves on 443, once it verifies against the test CA.
func servedNames(host string) ([]string, error) {
	config := tlsConfig("")
	config.ServerName = host
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", net.JoinHostPort(host, "443"), config)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates[0].DNSNames, nil
}
