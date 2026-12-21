package adminapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
)

// peopleAuth is the auth service as the people routes see it: adminID
// (alice) administers, user-2 (bob) doesn't.
type peopleAuth struct {
	mu    sync.Mutex
	users map[string]*auth.UserSummary
	ended []string
	// sessions are each person's, by token.
	sessions map[string]map[string]auth.LiveSession
}

func newPeopleAuth() *peopleAuth {
	created := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	return &peopleAuth{users: map[string]*auth.UserSummary{
		adminID:  {ID: adminID, Address: "alice@example.org", IsAdministrator: true, TwoFactor: true, CreatedAt: created},
		"user-2": {ID: "user-2", Address: "bob@example.org", CreatedAt: created.Add(time.Hour)},
	}}
}

func (a *peopleAuth) RequireAdministrator(_ context.Context, userID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if u := a.users[userID]; u == nil || !u.IsAdministrator {
		return auth.ErrNotAdministrator
	}
	return nil
}

func (a *peopleAuth) ListUsers(ctx context.Context, adminUserID string) ([]auth.UserSummary, error) {
	if err := a.RequireAdministrator(ctx, adminUserID); err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return []auth.UserSummary{*a.users[adminID], *a.users["user-2"]}, nil
}

func (a *peopleAuth) SetAdministrator(ctx context.Context, adminUserID, targetUserID string, administrator bool) (auth.User, error) {
	if err := a.RequireAdministrator(ctx, adminUserID); err != nil {
		return auth.User{}, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	u := a.users[targetUserID]
	if u == nil {
		return auth.User{}, auth.ErrUserNotFound
	}
	others := 0
	for id, o := range a.users {
		if id != targetUserID && o.IsAdministrator {
			others++
		}
	}
	if !administrator && others == 0 {
		return auth.User{}, auth.ErrLastAdministrator
	}
	u.IsAdministrator = administrator
	return auth.User{ID: u.ID, SignInAddress: &u.Address, IsAdministrator: administrator}, nil
}

func (a *peopleAuth) GetUser(_ context.Context, userID string) (auth.User, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u := a.users[userID]
	if u == nil {
		return auth.User{}, auth.ErrUserNotFound
	}
	return auth.User{ID: u.ID, SignInAddress: &u.Address, IsAdministrator: u.IsAdministrator}, nil
}

func (a *peopleAuth) ListSessions(_ context.Context, userID, currentSession string) ([]auth.LiveSession, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []auth.LiveSession{}
	for token, ls := range a.sessions[userID] {
		ls.Current = token == currentSession
		out = append(out, ls)
	}
	return out, nil
}

func (a *peopleAuth) EndSession(_ context.Context, userID, sessionID, currentSession string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for token, ls := range a.sessions[userID] {
		if ls.ID != sessionID {
			continue
		}
		if token == currentSession {
			return auth.ErrCurrentSession
		}
		delete(a.sessions[userID], token)
		return nil
	}
	return auth.ErrSessionNotFound
}

func (a *peopleAuth) EndSessions(_ context.Context, userID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ended = append(a.ended, userID)
	return nil
}

type peopleFixture struct {
	*mailAdminFixture
	auth     *peopleAuth
	activity *memActivity
}

func newPeopleFixture(t *testing.T) *peopleFixture {
	t.Helper()
	f := &peopleFixture{mailAdminFixture: &mailAdminFixture{t: t}, auth: newPeopleAuth(), activity: &memActivity{}}
	f.handler = NewPeopleAdminHandlers(PeopleAdmin{Auth: f.auth, Activity: f.activity, Webmail: func() string { return "https://mail.example.com" }})
	return f
}

func TestPeopleAdminGate(t *testing.T) {
	t.Parallel()
	f := newPeopleFixture(t)
	for _, pattern := range PeopleAdminRoutes {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.ReplaceAll(path, "{id}", "user-2")
		if status, object, _ := f.do("user-2", method, path, map[string]any{}); status != http.StatusForbidden || object["error"] != "administrator_required" {
			t.Errorf("%s as a non-administrator = %d %v", pattern, status, object)
		}
		if status, _, _ := f.do("", method, path, map[string]any{}); status != http.StatusUnauthorized {
			t.Errorf("%s without a session = %d", pattern, status)
		}
	}
}

func TestPeopleAdminUsers(t *testing.T) {
	t.Parallel()
	f := newPeopleFixture(t)
	want := []any{
		map[string]any{"id": adminID, "address": "alice@example.org", "administrator": true, "twoFactor": true, "twoFactorOnServer": false, "createdAt": "2026-11-01T09:00:00Z"},
		map[string]any{"id": "user-2", "address": "bob@example.org", "administrator": false, "twoFactor": false, "twoFactorOnServer": false, "createdAt": "2026-11-01T10:00:00Z"},
	}
	if got := f.list("/api/v1/admin/users"); !reflect.DeepEqual(got, want) {
		t.Errorf("users = %v", got)
	}

	// Alice can't stop being an administrator while she is the only one.
	f.expect(http.MethodPut, "/api/v1/admin/users/"+adminID+"/administrator", map[string]bool{"administrator": false}, 409, "last_administrator")
	f.expect(http.MethodPut, "/api/v1/admin/users/user-2/administrator", map[string]any{}, 400, "invalid_request")
	f.expect(http.MethodPut, "/api/v1/admin/users/nobody/administrator", map[string]bool{"administrator": true}, 404, "not_found")
	f.expect(http.MethodPut, "/api/v1/admin/users/user-2/administrator", map[string]bool{"administrator": true}, 204, "")
	if f.auth.RequireAdministrator(context.Background(), "user-2") != nil {
		t.Error("bob isn't an administrator")
	}
	f.expect(http.MethodPut, "/api/v1/admin/users/"+adminID+"/administrator", map[string]bool{"administrator": false}, 204, "")

	f.auth.users[adminID].IsAdministrator = true
	f.expect(http.MethodPost, "/api/v1/admin/users/nobody/sign-out", nil, 404, "not_found")
	f.expect(http.MethodPost, "/api/v1/admin/users/user-2/sign-out", nil, 204, "")
	if !reflect.DeepEqual(f.auth.ended, []string{"user-2"}) {
		t.Errorf("sessions ended for %v", f.auth.ended)
	}
	f.activity.expect(t,
		adminID+" user.grant_admin bob@example.org",
		adminID+" user.revoke_admin alice@example.org",
		adminID+" user.sign_out bob@example.org",
	)
}

func TestPeopleAdminApp(t *testing.T) {
	t.Parallel()
	f := newPeopleFixture(t)
	if got := f.expect(http.MethodGet, "/api/v1/admin/app", nil, 200, ""); !reflect.DeepEqual(got, map[string]any{"webmailUrl": "https://mail.example.com", "version": nil, "bundled": false, "publicAddresses": map[string]any{"ipv4": nil, "ipv6": nil}}) {
		t.Errorf("app without a mail server = %v", got)
	}

	fake := moxtest.New(t)
	server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	addresses := publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.10"), IPv6: netip.MustParseAddr("2001:db8::10")}
	f.handler = NewPeopleAdminHandlers(PeopleAdmin{Auth: f.auth, Server: server, PublicAddresses: func(context.Context) publicaddr.Addresses { return addresses }})
	if got := f.expect(http.MethodGet, "/api/v1/admin/app", nil, 200, ""); !reflect.DeepEqual(got, map[string]any{
		"webmailUrl": nil, "version": "v0.0.15", "bundled": true,
		"publicAddresses": map[string]any{"ipv4": "192.0.2.10", "ipv6": "2001:db8::10"},
	}) {
		t.Errorf("app = %v", got)
	}
	// The frame shows without the mail server.
	fake.SetDown(true)
	if got := f.expect(http.MethodGet, "/api/v1/admin/app", nil, 200, ""); got["version"] != nil {
		t.Errorf("app with the mail server down = %v", got)
	}
}

// An administrator lists a person's sessions and ends one, which the
// activity log keeps; their own session in use is refused, as signing out
// ends that.
func TestPeopleAdminSessions(t *testing.T) {
	t.Parallel()
	f := newPeopleFixture(t)
	at := time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	f.auth.sessions = map[string]map[string]auth.LiveSession{
		adminID:  {"admin-tok": {ID: "a1", UserAgent: "curl/8.0", LastAddress: "192.0.2.1", LastActiveAt: at, CreatedAt: at}},
		"user-2": {"bob-tok": {ID: "b1", UserAgent: "Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", LastAddress: "2001:db8::2", LastActiveAt: at, CreatedAt: at.Add(-time.Hour)}},
	}
	// do sends a request as the administrator, from the session admin-tok.
	do := func(method, path string) (int, string) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: "admin-tok"})
		req = req.WithContext(api.WithUserContext(req.Context(), auth.User{ID: adminID}))
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	if status, body := do(http.MethodGet, "/api/v1/admin/users/user-2/sessions"); status != http.StatusOK ||
		body != `[{"id":"b1","device":"Firefox on Linux","lastAddress":"2001:db8::2","lastActiveAt":"2026-12-03T09:30:00Z","createdAt":"2026-12-03T08:30:00Z","current":false}]`+"\n" {
		t.Errorf("bob's sessions = %d %s", status, body)
	}
	if status, body := do(http.MethodGet, "/api/v1/admin/users/"+adminID+"/sessions"); status != http.StatusOK || !strings.Contains(body, `"current":true`) {
		t.Errorf("own sessions = %d %s", status, body)
	}
	for _, tc := range []struct {
		path   string
		status int
		code   string
	}{
		{"/api/v1/admin/users/nobody/sessions/b1", http.StatusNotFound, `"not_found"`},
		{"/api/v1/admin/users/user-2/sessions/nope", http.StatusNotFound, `"not_found"`},
		// Another person's session id under bob is unknown.
		{"/api/v1/admin/users/user-2/sessions/a1", http.StatusNotFound, `"not_found"`},
		{"/api/v1/admin/users/" + adminID + "/sessions/a1", http.StatusBadRequest, `"invalid_request"`},
		{"/api/v1/admin/users/user-2/sessions/b1", http.StatusNoContent, ""},
		{"/api/v1/admin/users/user-2/sessions/b1", http.StatusNotFound, `"not_found"`},
	} {
		if status, body := do(http.MethodDelete, tc.path); status != tc.status || !strings.Contains(body, tc.code) {
			t.Errorf("DELETE %s = %d %s, want %d %s", tc.path, status, body, tc.status, tc.code)
		}
	}
	if status, body := do(http.MethodGet, "/api/v1/admin/users/nobody/sessions"); status != http.StatusNotFound {
		t.Errorf("unknown person's sessions = %d %s", status, body)
	}
	f.activity.expect(t, adminID+" user.end_session bob@example.org")
}

// A mailbox on the bundled mail server keeps its second factor there, not in
// Eigenpost's own table; the list says so, and still answers without the server.
func TestPeopleAdminUsersFactorsOnServer(t *testing.T) {
	t.Parallel()
	f := newPeopleFixture(t)
	fake := moxtest.New(t)
	server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := server.DomainAdd(ctx, "example.org", "postmaster@example.org", "postmaster"); err != nil {
		t.Fatal(err)
	}
	if err := server.CreateMailbox(ctx, "bob@example.org", "Bob-password-1"); err != nil {
		t.Fatal(err)
	}
	f.handler = NewPeopleAdminHandlers(PeopleAdmin{Auth: f.auth, Activity: f.activity, Server: server})
	twoFactor := func() map[string]any {
		t.Helper()
		out := map[string]any{}
		for _, u := range f.list("/api/v1/admin/users") {
			u := u.(map[string]any)
			out[u["address"].(string)] = []any{u["twoFactor"], u["twoFactorOnServer"]}
		}
		return out
	}

	if got, want := twoFactor(), map[string]any{"alice@example.org": []any{true, false}, "bob@example.org": []any{false, false}}; !reflect.DeepEqual(got, want) {
		t.Errorf("without a factor = %v, want %v", got, want)
	}
	fake.AddFactor("bob@example.org", "totp", "Phone", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	if got, want := twoFactor(), map[string]any{"alice@example.org": []any{true, false}, "bob@example.org": []any{true, true}}; !reflect.DeepEqual(got, want) {
		t.Errorf("with a factor on the server = %v, want %v", got, want)
	}
	if n := fake.Calls("FactorAddresses"); n != 2 {
		t.Errorf("the mail server was asked %d times for two lists, want once per list", n)
	}
	fake.SetUpstream(true)
	if got, want := twoFactor(), map[string]any{"alice@example.org": []any{true, false}, "bob@example.org": []any{false, false}}; !reflect.DeepEqual(got, want) {
		t.Errorf("with a mail server without second factors = %v, want %v", got, want)
	}
	fake.SetUpstream(false)
	fake.SetDown(true)
	if got, want := twoFactor(), map[string]any{"alice@example.org": []any{true, false}, "bob@example.org": []any{false, false}}; !reflect.DeepEqual(got, want) {
		t.Errorf("with the server down = %v, want %v", got, want)
	}
}
