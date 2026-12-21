package webmailapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/provider"
)

// fakeRulesAPI is Gmail's filters or Graph's inbox rules: a list of rules kept as JSON objects,
// with the writes it was sent.
type fakeRulesAPI struct {
	t     *testing.T
	token string
	// list is the collection's path; its answer names the items key ("filter", "value").
	list, key string
	// extra answers other GETs (labels, folders) by path.
	extra map[string]string
	// failPost makes the POST of that number (from 1) fail.
	failPost int
	// emptyBody answers an empty list with no body at all, as Gmail does.
	emptyBody bool

	mu      sync.Mutex
	items   []map[string]any
	next    int
	posts   int
	written []string
}

func (f *fakeRulesAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		f.t.Errorf("%s %s: token %q, want %q", r.Method, r.URL.Path, r.Header.Get("Authorization"), f.token)
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		if body, ok := f.extra[r.URL.Path]; ok {
			_, _ = io.WriteString(w, body)
			return
		}
		if r.URL.Path != f.list {
			f.t.Errorf("GET %s: unexpected", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if f.emptyBody && len(f.items) == 0 {
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{f.key: f.items})
		return
	}
	b, _ := io.ReadAll(r.Body)
	f.written = append(f.written, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(b)))
	id := strings.TrimPrefix(r.URL.Path, f.list+"/")
	at := slices.IndexFunc(f.items, func(item map[string]any) bool { return item["id"] == id })
	switch r.Method {
	case http.MethodPost:
		if f.posts++; f.posts == f.failPost {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		var item map[string]any
		if err := json.Unmarshal(b, &item); err != nil {
			f.t.Errorf("POST: %v", err)
		}
		f.next++
		item["id"] = fmt.Sprintf("new%d", f.next)
		f.items = append(f.items, item)
	case http.MethodPatch:
		var patch map[string]any
		if err := json.Unmarshal(b, &patch); err != nil || at < 0 {
			f.t.Errorf("PATCH %s: %v", id, err)
			return
		}
		for k, v := range patch {
			f.items[at][k] = v
		}
	case http.MethodDelete:
		if at < 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		f.items = slices.Delete(f.items, at, at+1)
	}
}

func (f *fakeRulesAPI) load(t *testing.T, items string) {
	t.Helper()
	if err := json.Unmarshal([]byte(items), &f.items); err != nil {
		t.Fatal(err)
	}
}

// providerFilters serves the filters routes for account against fake.
func providerFilters(t *testing.T, account auth.MailAccount, fake *fakeRulesAPI) func(method, body string) *httptest.ResponseRecorder {
	t.Helper()
	fake.t = t
	srv := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(srv.Close)
	handler := NewFiltersHandlers(newMemSieve(), fixedSieveConfigResolver(testAccountSieveConfig), nil,
		WithProviderFilters(fakeTokens{}), WithFiltersProviderAPIs(srv.URL, srv.URL, srv.Client()))
	return func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/accounts/acct1/filters", strings.NewReader(body))
		ctx := api.WithAccountContext(api.WithUserContext(req.Context(), auth.User{ID: "user1"}), account)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(ctx))
		return rec
	}
}

type providerFiltersBodyJSON struct {
	Rules       []json.RawMessage `json:"rules"`
	Active      bool              `json:"active"`
	Unavailable map[string]string `json:"unavailable"`
	Foreign     []struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	} `json:"foreign"`
}

func decodeProviderFilters(t *testing.T, rec *httptest.ResponseRecorder) (providerFiltersBodyJSON, []string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var got providerFiltersBodyJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	rules := make([]string, len(got.Rules))
	for i, r := range got.Rules {
		rules[i] = string(r)
	}
	return got, rules
}

var gmailAccount = auth.MailAccount{ID: "acct1", SignInKind: auth.SignInGoogle, ProviderScopes: "https://mail.google.com/ " + provider.GmailSettingsScope}

func newGmailFake(t *testing.T) *fakeRulesAPI {
	fake := &fakeRulesAPI{token: "token-", list: "/gmail/v1/users/me/settings/filters", key: "filter", extra: map[string]string{
		"/gmail/v1/users/me/labels": `{"labels":[{"id":"INBOX","name":"INBOX","type":"system"},{"id":"Label_7","name":"News","type":"user"}]}`,
	}}
	fake.load(t, `[
		{"id":"block","criteria":{"from":"spam@example.com"},"action":{"addLabelIds":["TRASH"]}},
		{"id":"news","criteria":{"query":"list:\"news example\"","negatedQuery":"{to:me@example.com cc:me@example.com}"},
		 "action":{"addLabelIds":["Label_7"],"removeLabelIds":["INBOX","UNREAD"]}},
		{"id":"big","criteria":{"from":"boss@example.com","hasAttachment":true},"action":{"addLabelIds":["IMPORTANT"]}}
	]`)
	return fake
}

func TestFilters_GmailList(t *testing.T) {
	t.Parallel()
	do := providerFilters(t, gmailAccount, newGmailFake(t))
	got, rules := decodeProviderFilters(t, do(http.MethodGet, ""))
	want := []string{
		`{"id":"block","name":"","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"spam@example.com"}],"actions":[{"type":"delete"}]}`,
		`{"id":"news","name":"","on":true,"match":"all","conditions":[{"field":"list","op":"contains","value":"news example"},{"field":"to_cc","op":"not_contains","value":"me@example.com"}],"actions":[{"type":"move","folder":"News"},{"type":"read"}]}`,
	}
	if !slices.Equal(rules, want) {
		t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(rules, "\n"), strings.Join(want, "\n"))
	}
	if !got.Active || got.Unavailable["stop"] != "google" || got.Unavailable["from.is"] != "google" || got.Unavailable["on"] != "google" {
		t.Errorf("active %v, unavailable %v", got.Active, got.Unavailable)
	}
	if len(got.Foreign) != 1 || got.Foreign[0].ID != "big" || got.Foreign[0].Description != "from:(boss@example.com) has:attachment" {
		t.Errorf("foreign = %+v", got.Foreign)
	}
}

// Gmail answers an account with no filters with an empty body: no filters, and a first one can be made.
func TestFilters_GmailNoFiltersYet(t *testing.T) {
	t.Parallel()
	fake := newGmailFake(t)
	fake.items, fake.emptyBody = nil, true
	do := providerFilters(t, gmailAccount, fake)
	if _, rules := decodeProviderFilters(t, do(http.MethodGet, "")); len(rules) != 0 {
		t.Errorf("rules = %v, want none", rules)
	}
	put := do(http.MethodPut, `{"rules":[{"name":"","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"spam@example.com"}],"actions":[{"type":"delete"}]}]}`)
	if _, rules := decodeProviderFilters(t, put); len(rules) != 1 {
		t.Errorf("after PUT rules = %v, want one", rules)
	}
}

// An unchanged rule stays as it is, a changed one is made again (Gmail has no update), a new one
// is made, and a foreign one not kept is deleted.
func TestFilters_GmailReplace(t *testing.T) {
	t.Parallel()
	fake := newGmailFake(t)
	do := providerFilters(t, gmailAccount, fake)
	body := `{"foreign":[],"rules":[
		{"id":"block","name":"","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"spam@example.com"}],"actions":[{"type":"delete"}]},
		{"id":"news","name":"","on":true,"match":"all","conditions":[{"field":"list","op":"contains","value":"news example"}],"actions":[{"type":"read"},{"type":"move","folder":"news"}]},
		{"id":"r1","name":"Boss","on":true,"match":"all","conditions":[{"field":"subject","op":"contains","value":"urgent"}],"actions":[{"type":"flag"},{"type":"forward","address":"me@example.com"}]}
	]}`
	_, rules := decodeProviderFilters(t, do(http.MethodPut, body))
	want := []string{
		`POST /gmail/v1/users/me/settings/filters {"criteria":{"query":"list:\"news example\""},"action":{"addLabelIds":["Label_7"],"removeLabelIds":["INBOX","UNREAD"]}}`,
		`POST /gmail/v1/users/me/settings/filters {"criteria":{"subject":"urgent"},"action":{"addLabelIds":["STARRED"],"forward":"me@example.com"}}`,
		`DELETE /gmail/v1/users/me/settings/filters/news`,
		`DELETE /gmail/v1/users/me/settings/filters/big`,
	}
	if !slices.Equal(fake.written, want) {
		t.Errorf("written:\n%s\nwant:\n%s", strings.Join(fake.written, "\n"), strings.Join(want, "\n"))
	}
	if len(rules) != 3 || !strings.HasPrefix(rules[0], `{"id":"block"`) || !strings.HasPrefix(rules[2], `{"id":"new2","name":""`) {
		t.Errorf("rules = %s", rules)
	}

	// Again unchanged: nothing written. Gmail can't stop, nor match a whole value: refused before anything is written.
	fake.written = nil
	decodeProviderFilters(t, do(http.MethodPut, `{"rules":[`+strings.Join(rules, ",")+`]}`))
	for _, rule := range []string{
		`{"id":"x","name":"","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"a"}],"actions":[{"type":"stop"}]}`,
		`{"id":"x","name":"","on":true,"match":"all","conditions":[{"field":"from","op":"is","value":"a@example.com"}],"actions":[{"type":"delete"}]}`,
		`{"id":"x","name":"","on":false,"match":"all","conditions":[{"field":"from","op":"contains","value":"a"}],"actions":[{"type":"delete"}]}`,
	} {
		rec := do(http.MethodPut, `{"rules":[`+rule+`]}`)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"Not available on Gmail: `) {
			t.Errorf("%s: %d %s", rule, rec.Code, rec.Body)
		}
	}
	if len(fake.written) != 0 {
		t.Errorf("written: %q", fake.written)
	}
}

// New rules are made before old ones go: when the second create fails, nothing is deleted, so the
// first rule's old version and its replacement both remain, and the second keeps its old version.
func TestFilters_GmailReplaceFailsPartway(t *testing.T) {
	t.Parallel()
	fake := newGmailFake(t)
	fake.failPost = 2
	do := providerFilters(t, gmailAccount, fake)
	body := `{"rules":[
		{"id":"block","name":"","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"spam@example.org"}],"actions":[{"type":"delete"}]},
		{"id":"news","name":"","on":true,"match":"all","conditions":[{"field":"list","op":"contains","value":"news"}],"actions":[{"type":"read"}]}
	]}`
	if rec := do(http.MethodPut, body); rec.Code != http.StatusBadGateway {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	for _, w := range fake.written {
		if strings.HasPrefix(w, "DELETE") {
			t.Errorf("deleted after a failed create: %q", fake.written)
		}
	}
	got, rules := decodeProviderFilters(t, do(http.MethodGet, ""))
	all := strings.Join(rules, "\n")
	for _, want := range []string{`"id":"block"`, `"id":"news"`, `"value":"spam@example.org"`} {
		if !strings.Contains(all, want) {
			t.Errorf("after the failure, no %s in:\n%s", want, all)
		}
	}
	if len(got.Foreign) != 1 {
		t.Errorf("foreign = %+v", got.Foreign)
	}
}

func TestFilters_GraphReplaceFailsPartway(t *testing.T) {
	t.Parallel()
	fake := newGraphFake(t)
	fake.failPost = 2
	do := providerFilters(t, graphAccount, fake)
	body := `{"rules":[
		{"id":"one","name":"x","on":true,"match":"all","conditions":[{"field":"from","op":"is","value":"spam@example.org"}],"actions":[{"type":"delete"}]},
		{"id":"two","name":"y","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"shop"}],"actions":[{"type":"read"}]}
	]}`
	if rec := do(http.MethodPut, body); rec.Code != http.StatusBadGateway {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	_, rules := decodeProviderFilters(t, do(http.MethodGet, ""))
	all := strings.Join(rules, "\n")
	for _, want := range []string{`"id":"one"`, `"id":"two"`, `"value":"spam@example.org"`} {
		if !strings.Contains(all, want) {
			t.Errorf("after the failure, no %s in:\n%s", want, all)
		}
	}
}

var graphAccount = auth.MailAccount{ID: "acct1", SignInKind: auth.SignInMicrosoft,
	ProviderScopes: provider.GraphMailboxSettingsScope + " " + provider.GraphMailReadBasicScope}

func newGraphFake(t *testing.T) *fakeRulesAPI {
	fake := &fakeRulesAPI{token: "token-graph-mail", list: "/v1.0/me/mailFolders/inbox/messageRules", key: "value", extra: map[string]string{
		"/v1.0/me/mailFolders":                      `{"value":[{"id":"f-inbox","displayName":"Inbox","childFolderCount":1},{"id":"f-arch","displayName":"Archive","childFolderCount":0}]}`,
		"/v1.0/me/mailFolders/f-inbox/childFolders": `{"value":[{"id":"f-receipts","displayName":"Receipts","childFolderCount":0}]}`,
	}}
	fake.load(t, `[
		{"id":"two","displayName":"Receipts","sequence":2,"isEnabled":true,"conditions":{"senderContains":["shop"],"subjectContains":null},
		 "exceptions":{"subjectContains":["ad"]},"actions":{"moveToFolder":"f-receipts","markAsRead":true,"stopProcessingRules":true}},
		{"id":"one","displayName":"spam@example.com","sequence":1,"isEnabled":false,"conditions":{"fromAddresses":[{"emailAddress":{"address":"spam@example.com"}}]},
		 "actions":{"delete":true}},
		{"id":"cat","displayName":"Categorise","sequence":3,"isEnabled":true,"conditions":{"bodyContains":["x"]},"actions":{"assignCategories":["Red"]}}
	]`)
	return fake
}

func TestFilters_GraphList(t *testing.T) {
	t.Parallel()
	do := providerFilters(t, graphAccount, newGraphFake(t))
	got, rules := decodeProviderFilters(t, do(http.MethodGet, ""))
	want := []string{
		`{"id":"one","name":"spam@example.com","on":false,"match":"all","conditions":[{"field":"from","op":"is","value":"spam@example.com"}],"actions":[{"type":"delete"}]}`,
		`{"id":"two","name":"Receipts","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"shop"},{"field":"subject","op":"not_contains","value":"ad"}],"actions":[{"type":"move","folder":"Inbox/Receipts"},{"type":"read"},{"type":"stop"}]}`,
	}
	if !slices.Equal(rules, want) {
		t.Errorf("rules:\n%s\nwant:\n%s", strings.Join(rules, "\n"), strings.Join(want, "\n"))
	}
	if got.Unavailable["flag"] != "microsoft" || got.Unavailable["stop"] != "" || len(got.Foreign) != 1 || got.Foreign[0].Description != "Categorise" {
		t.Errorf("unavailable %v, foreign %+v", got.Unavailable, got.Foreign)
	}
}

// Reordered and turned on: only the order and on are patched. Changed: deleted and made again.
// Foreign rules stay when the request doesn't name them.
func TestFilters_GraphReplace(t *testing.T) {
	t.Parallel()
	fake := newGraphFake(t)
	do := providerFilters(t, graphAccount, fake)
	body := `{"rules":[
		{"id":"two","name":"Receipts","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"shop"}],"actions":[{"type":"move","folder":"INBOX/receipts"}]},
		{"id":"one","name":"spam@example.com","on":true,"match":"all","conditions":[{"field":"from","op":"is","value":"spam@example.com"}],"actions":[{"type":"delete"}]},
		{"id":"r9","name":"","on":true,"match":"all","conditions":[{"field":"to_cc","op":"contains","value":"team"}],"actions":[{"type":"forward","address":"me@example.com"}]}
	]}`
	_, rules := decodeProviderFilters(t, do(http.MethodPut, body))
	want := []string{
		`POST /v1.0/me/mailFolders/inbox/messageRules {"displayName":"Receipts","sequence":1,"isEnabled":true,"conditions":{"senderContains":["shop"]},"actions":{"moveToFolder":"f-receipts"}}`,
		`PATCH /v1.0/me/mailFolders/inbox/messageRules/one {"displayName":"spam@example.com","isEnabled":true,"sequence":2}`,
		`POST /v1.0/me/mailFolders/inbox/messageRules {"displayName":"team","sequence":3,"isEnabled":true,"conditions":{"recipientContains":["team"]},"actions":{"forwardTo":[{"emailAddress":{"address":"me@example.com"}}]}}`,
		`DELETE /v1.0/me/mailFolders/inbox/messageRules/two`,
	}
	if !slices.Equal(fake.written, want) {
		t.Errorf("written:\n%s\nwant:\n%s", strings.Join(fake.written, "\n"), strings.Join(want, "\n"))
	}
	if len(rules) != 3 || !strings.Contains(rules[0], `"id":"new1"`) || !strings.Contains(rules[1], `"id":"one"`) {
		t.Errorf("rules = %s", rules)
	}

	rec := do(http.MethodPut, `{"rules":[{"id":"x","name":"","on":true,"match":"all","conditions":[{"field":"from","op":"contains","value":"a"}],"actions":[{"type":"flag"}]}]}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"Not available on Outlook: flag"`) {
		t.Errorf("flag: %d %s", rec.Code, rec.Body)
	}
}

// Without the scope, the provider isn't asked and the page offers access; Outlook's folders need
// a scope of their own beside the auto-reply's.
func TestFilters_ProviderAccess(t *testing.T) {
	t.Parallel()
	for name, account := range map[string]auth.MailAccount{
		"google":                {ID: "acct1", SignInKind: auth.SignInGoogle, ProviderScopes: "https://mail.google.com/"},
		"microsoft, no folders": {ID: "acct1", SignInKind: auth.SignInMicrosoft, ProviderScopes: provider.GraphMailboxSettingsScope},
	} {
		do := providerFilters(t, account, &fakeRulesAPI{})
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			rec := do(method, `{"rules":[]}`)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"provider_access_needed"`) {
				t.Errorf("%s %s: %d %s", name, method, rec.Code, rec.Body)
			}
		}
	}
}
