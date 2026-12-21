package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/provider"
)

// access runs POST .../provider-access for feature as alice on account.
func (pt *providerTest) access(account auth.MailAccount, feature string) (*httptest.ResponseRecorder, *http.Cookie) {
	pt.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "https://mail.example.com/api/v1/accounts/"+account.ID+"/provider-access", strings.NewReader(`{"feature":"`+feature+`"}`))
	ctx := WithAccountContext(WithUserContext(req.Context(), auth.User{ID: "user-alice"}), account)
	rec := httptest.NewRecorder()
	pt.h.ProviderAccess(rec, req.WithContext(ctx))
	for _, c := range rec.Result().Cookies() {
		if c.Name == ProviderFlowCookie {
			return rec, c
		}
	}
	return rec, nil
}

func TestProviderAccess(t *testing.T) {
	t.Parallel()
	pt := newProviderTest(t)
	if rec, _ := pt.access(auth.MailAccount{ID: "acct-2", SignInKind: auth.SignInMicrosoft}, provider.FeatureCalendar); rec.Code != http.StatusConflict {
		t.Errorf("microsoft calendar: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := pt.access(auth.MailAccount{ID: "acct-3", SignInKind: auth.SignInPassword}, provider.FeatureAutoReply); rec.Code != http.StatusConflict {
		t.Errorf("password account: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := pt.access(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle}, "junk"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown feature: %d %s", rec.Code, rec.Body)
	}

	// The auto-reply asks for Gmail's settings beside what was granted before.
	rec, _ := pt.access(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"}, provider.FeatureAutoReply)
	var autoReply struct {
		URL string `json:"url"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &autoReply) != nil {
		t.Fatalf("auto-reply: %d %s", rec.Code, rec.Body)
	}
	if u, err := url.Parse(autoReply.URL); err != nil || !provider.HasScope(u.Query().Get("scope"), provider.GmailSettingsScope) ||
		!provider.HasScope(u.Query().Get("scope"), "https://mail.google.com/") || u.Query().Get("include_granted_scopes") != "true" {
		t.Errorf("auto-reply consent address = %s", autoReply.URL)
	}

	rec, flow := pt.access(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"}, provider.FeatureCalendar)
	var body struct {
		URL string `json:"url"`
	}
	if rec.Code != http.StatusOK || flow == nil || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
		t.Fatalf("google: %d %s", rec.Code, rec.Body)
	}
	u, err := url.Parse(body.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("include_granted_scopes") != "true" || !provider.HasScope(q.Get("scope"), provider.CalendarScope) || q.Get("prompt") != "consent" || q.Get("login_hint") != "alice@gmail.com" {
		t.Errorf("consent address = %s", u)
	}

	// Back from Google, the grant is replaced with its scopes, and the person lands in the
	// calendar settings.
	var renewed auth.ProviderLogin
	pt.svc.RenewProviderAccountFunc = func(userID, accountID string, p auth.ProviderLogin, switching bool) (auth.AccountSummary, error) {
		if userID != "user-alice" || accountID != "acct-1" || switching {
			t.Errorf("renew %s %s %v", userID, accountID, switching)
		}
		renewed = p
		return auth.AccountSummary{ID: accountID}, nil
	}
	pt.endpoint.mu.Lock()
	pt.endpoint.nonce, pt.endpoint.scope = q.Get("nonce"), "openid https://mail.google.com/ "+provider.CalendarScope
	pt.endpoint.mu.Unlock()
	loc, _ := pt.callback("code=the-code&state="+url.QueryEscape(q.Get("state")), flow)
	if loc != "/settings/calendar?done=access" || !provider.HasScope(renewed.Scopes, provider.CalendarScope) {
		t.Errorf("redirect %q, scopes %q", loc, renewed.Scopes)
	}

	// Declining at Google changes nothing and says so where the person started.
	_, flow = pt.access(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"}, provider.FeatureAutoReply)
	if loc, _ := pt.callback("error=access_denied&state="+url.QueryEscape(stateOf(t, pt, flow)), flow); loc != "/settings/accounts/acct-1/auto-reply?error=cancelled" {
		t.Errorf("declined: %q", loc)
	}

	// Contacts are Google's CardDAV, asked for on its own and declined back to the contacts page.
	if rec, _ := pt.access(auth.MailAccount{ID: "acct-2", SignInKind: auth.SignInMicrosoft}, provider.FeatureContacts); rec.Code != http.StatusConflict {
		t.Errorf("microsoft contacts: %d %s", rec.Code, rec.Body)
	}
	rec, flow = pt.access(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"}, provider.FeatureContacts)
	var contacts struct {
		URL string `json:"url"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &contacts) != nil {
		t.Fatalf("contacts: %d %s", rec.Code, rec.Body)
	}
	if u, err := url.Parse(contacts.URL); err != nil || !provider.HasScope(u.Query().Get("scope"), provider.GoogleContactsScope) {
		t.Errorf("contacts consent address = %s", contacts.URL)
	}
	if loc, _ := pt.callback("error=access_denied&state="+url.QueryEscape(stateOf(t, pt, flow)), flow); loc != "/settings/contacts?error=cancelled" {
		t.Errorf("contacts declined: %q", loc)
	}
	_, flow = pt.access(auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: "alice@gmail.com"}, provider.FeatureFilters)
	if loc, _ := pt.callback("error=access_denied&state="+url.QueryEscape(stateOf(t, pt, flow)), flow); loc != "/settings/accounts/acct-1/filters?error=cancelled" {
		t.Errorf("filters declined: %q", loc)
	}
}

// stateOf reads the state a flow cookie carries.
func stateOf(t *testing.T, pt *providerTest, flow *http.Cookie) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(flow)
	f, ok := pt.h.openFlow(req)
	if !ok {
		t.Fatal("the flow cookie doesn't open")
	}
	return f.State
}
