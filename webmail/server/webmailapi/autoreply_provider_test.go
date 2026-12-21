package webmailapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/provider"
)

// fakeTokens hands out a token naming its resource.
type fakeTokens struct{}

func (fakeTokens) TokenFor(_ context.Context, _, _, _ string, resource provider.Resource) (string, error) {
	return "token-" + string(resource), nil
}

// fakeProviderAPI is Gmail's or Graph's settings endpoint: it keeps the last
// body written, checks the bearer token, and can refuse with status.
type fakeProviderAPI struct {
	t      *testing.T
	token  string
	status int

	mu      sync.Mutex
	stored  string
	written []string
}

func (f *fakeProviderAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		f.t.Errorf("%s %s: token %q, want %q", r.Method, r.URL.Path, r.Header.Get("Authorization"), f.token)
	}
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		f.written = append(f.written, r.Method+" "+r.URL.Path+" "+string(b))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, f.stored)
}

// providerAutoReply serves the auto-reply routes for account against one fake
// API standing in for both Gmail and Graph.
func providerAutoReply(t *testing.T, account auth.MailAccount, fake *fakeProviderAPI) func(method, body string) *httptest.ResponseRecorder {
	t.Helper()
	fake.t = t
	srv := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(srv.Close)
	handler := NewAutoReplyHandlers(newMemSieve(), fixedSieveConfigResolver(testAccountSieveConfig), fakeUserReader{},
		WithAutoReplyClock(func() time.Time { return autoReplyTestDay }),
		WithProviderAutoReply(fakeTokens{}), WithProviderAPIs(srv.URL, srv.URL, srv.Client()))
	return func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, autoReplyPath, strings.NewReader(body))
		ctx := api.WithAccountContext(api.WithUserContext(req.Context(), auth.User{ID: "user1"}), account)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(ctx))
		return rec
	}
}

func decodeAutoReply(t *testing.T, rec *httptest.ResponseRecorder) autoReplyResponse {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var got autoReplyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAutoReply_Gmail(t *testing.T) {
	t.Parallel()
	// Away 2026-11-02 to 2026-11-13 (UTC), only to contacts, set in Gmail with an HTML body.
	fake := &fakeProviderAPI{token: "token-", stored: `{"enableAutoReply":true,"responseSubject":"Away","responseBodyHtml":"<p>Back on the 13th.</p>",
		"restrictToContacts":true,"startTime":"1793577600000","endTime":"1794614400000"}`}
	do := providerAutoReply(t, auth.MailAccount{ID: "acct1", SignInKind: auth.SignInGoogle, ProviderScopes: "https://mail.google.com/ " + provider.GmailSettingsScope}, fake)

	got := decodeAutoReply(t, do(http.MethodGet, ""))
	if !got.On || got.Subject != "Away" || got.Body != "Back on the 13th." || got.Start != "2026-11-02" || got.End != "2026-11-13" ||
		!got.Dates || got.Unavailable["days"] != "google" || got.Unavailable["subject"] != "" {
		t.Fatalf("GET = %+v", got)
	}

	// Days is Gmail's: anything goes. What Eigenpost doesn't show is kept.
	decodeAutoReply(t, do(http.MethodPut, `{"on":false,"subject":"Away","body":"Back soon.","start":"2026-11-02","end":"2026-11-13","days":0}`))
	var put map[string]any
	if len(fake.written) != 1 || json.Unmarshal([]byte(strings.TrimPrefix(fake.written[0], "PUT /gmail/v1/users/me/settings/vacation ")), &put) != nil {
		t.Fatalf("written: %q", fake.written)
	}
	if put["enableAutoReply"] != false || put["responseBodyPlainText"] != "Back soon." || put["responseBodyHtml"] != nil ||
		put["restrictToContacts"] != true || put["startTime"] != "1793577600000" || put["endTime"] != "1794614400000" {
		t.Errorf("PUT body = %v", put)
	}
}

func TestAutoReply_Graph(t *testing.T) {
	t.Parallel()
	fake := &fakeProviderAPI{token: "token-graph", stored: `{"status":"scheduled","externalAudience":"all",
		"internalReplyMessage":"<html><body><div>Back on<br>the 13th.</div></body></html>","externalReplyMessage":"",
		"scheduledStartDateTime":{"dateTime":"2026-11-02T00:00:00.0000000","timeZone":"UTC"},
		"scheduledEndDateTime":{"dateTime":"2026-11-14T00:00:00.0000000","timeZone":"UTC"}}`}
	do := providerAutoReply(t, auth.MailAccount{ID: "acct1", SignInKind: auth.SignInMicrosoft, ProviderScopes: provider.GraphMailboxSettingsScope}, fake)

	got := decodeAutoReply(t, do(http.MethodGet, ""))
	if !got.On || got.Body != "Back on\nthe 13th." || got.Start != "2026-11-02" || got.End != "2026-11-13" ||
		got.Unavailable["subject"] != "microsoft" || got.Unavailable["days"] != "microsoft" {
		t.Fatalf("GET = %+v", got)
	}

	// No subject: Outlook has none. One date alone is refused.
	if rec := do(http.MethodPut, `{"on":true,"subject":"","body":"x","start":"2026-11-02","days":7}`); rec.Code != http.StatusBadRequest {
		t.Errorf("one date: %d %s", rec.Code, rec.Body)
	}
	decodeAutoReply(t, do(http.MethodPut, `{"on":true,"subject":"","body":"a < b\nc","days":7}`))
	var patch struct {
		Setting graphAutoRepliesBody `json:"automaticRepliesSetting"`
	}
	if len(fake.written) != 1 || json.Unmarshal([]byte(strings.TrimPrefix(fake.written[0], "PATCH /v1.0/me/mailboxSettings ")), &patch) != nil {
		t.Fatalf("written: %q", fake.written)
	}
	if s := patch.Setting; s.Status != "alwaysEnabled" || s.ExternalAudience != "all" || s.Internal != "a &lt; b<br>c" || s.External != s.Internal {
		t.Errorf("PATCH = %+v", s)
	}
}

// graphAutoRepliesBody is the part of a PATCH the test reads.
type graphAutoRepliesBody struct {
	Status           string `json:"status"`
	ExternalAudience string `json:"externalAudience"`
	Internal         string `json:"internalReplyMessage"`
	External         string `json:"externalReplyMessage"`
}

// Without the scope, the page offers access and the provider isn't asked; a
// provider that refuses says the same.
func TestAutoReply_ProviderAccess(t *testing.T) {
	t.Parallel()
	fake := &fakeProviderAPI{token: "token-graph", status: http.StatusForbidden}
	for name, account := range map[string]auth.MailAccount{
		"no scope":       {ID: "acct1", SignInKind: auth.SignInGoogle, ProviderScopes: "https://mail.google.com/"},
		"refused by API": {ID: "acct1", SignInKind: auth.SignInMicrosoft, ProviderScopes: provider.GraphMailboxSettingsScope},
	} {
		do := providerAutoReply(t, account, fake)
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			rec := do(method, okAutoReply)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"provider_access_needed"`) {
				t.Errorf("%s %s: %d %s", name, method, rec.Code, rec.Body)
			}
		}
	}
}
