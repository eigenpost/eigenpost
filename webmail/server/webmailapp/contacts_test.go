package webmailapp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/contacts"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/secrets/secretstest"
	"github.com/eigenpost/eigenpost/webmail/server/webmailapi"
)

// untouchedMoves fails the test when anything asks whether contacts moved: only mailboxes on the
// bundled mox move theirs.
type untouchedMoves struct{ t *testing.T }

func (m untouchedMoves) Moved(context.Context, string, string) (bool, error) {
	m.t.Error("asked whether contacts moved, for an account not on mox")
	return false, nil
}

func (m untouchedMoves) RecordMove(context.Context, string, string, int) error {
	m.t.Error("recorded a move, for an account not on mox")
	return nil
}

// Accounts on other servers keep their contacts where they are, with a bundled mox beside: the
// move never touches them and the source never reaches for mox.
func TestContactsOtherServersStay(t *testing.T) {
	operator, err := config.Parse([]byte(`
servers:
  - domains: [gmail.com]
    imap: {host: imap.gmail.com, port: 993, tls: tls}
    smtp: {host: smtp.gmail.com, port: 465, tls: tls}
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		address string
		account auth.MailAccount
	}{
		{"google", "alice@gmail.com", auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPHost: "imap.gmail.com"}},
		{"stalwart", "alice@stalwart.example", auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInPassword, IMAPHost: "mail.stalwart.example"}},
		{"generic imap", "alice@example.net", auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInPassword, IMAPHost: "imap.example.net"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			address := tc.address
			store := grantUserStore{
				user:    auth.User{ID: "user-a", PrimaryAccountID: "acct-1", SignInAddress: &address},
				account: tc.account,
			}
			// The bundled server is mox, not these accounts' host.
			mox := moxContacts{accounts: store, creds: app.MailCredentials{BundledIMAPHost: "mox"}, url: "https://mox/dav/card/", moves: untouchedMoves{t}}
			if n, moved, err := mox.MoveContacts(context.Background(), "user-a"); n != 0 || moved || err != nil {
				t.Errorf("MoveContacts = %d, %v, %v; want nothing", n, moved, err)
			}
			_, where, err := contactsSource(operator, store, secretstest.Keyring(t), nil, mox, googleContacts{})(context.Background(), auth.User{ID: "user-a"})
			if err != nil || where.Kind != webmailapi.ContactsInEigenpost {
				t.Errorf("contacts: %q, %v; want Eigenpost's own", where, err)
			}
		})
	}
}

func TestProviderAuthservID(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]string{
		"imap.gmail.com":        webmailapi.GoogleAuthservID,
		"Outlook.Office365.com": webmailapi.MicrosoftAuthservID,
		"imap-mail.outlook.com": webmailapi.MicrosoftAuthservID,
		"Mail.Example.org.":     "mail.example.org",
	} {
		if got := providerAuthservID(host); got != want {
			t.Errorf("providerAuthservID(%q) = %q, want %q", host, got, want)
		}
	}
}

// A Google primary account's contacts stay here, offering access, until its person allows them;
// then they are Google's default list, signed in with the account's access token.
func TestGoogleContacts(t *testing.T) {
	var asked string
	answer := http.StatusMultiStatus
	google := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization")
		w.WriteHeader(answer)
		body := `<?xml version="1.0"?><multistatus xmlns="DAV:"><sync-token>t</sync-token></multistatus>`
		if r.Method == "PROPFIND" {
			// The address book itself, as Google answers the access check.
			body = `<?xml version="1.0"?><multistatus xmlns="DAV:"><response><href>` + r.URL.Path + `</href><propstat><prop>` +
				`<resourcetype><collection/></resourcetype></prop><status>HTTP/1.1 200 OK</status></propstat></response></multistatus>`
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Error(err)
		}
	}))
	defer google.Close()
	address := "alice@gmail.com"
	store := grantUserStore{
		user:    auth.User{ID: "user-a", PrimaryAccountID: "acct-1", SignInAddress: &address},
		account: auth.MailAccount{ID: "acct-1", SignInKind: auth.SignInGoogle, IMAPUsername: address, ProviderScopes: "https://mail.google.com/"},
	}
	token := func(kind, userID, accountID string) func(context.Context) (string, error) {
		if kind != auth.SignInGoogle || userID != "user-a" || accountID != "acct-1" {
			t.Errorf("token for %s %s %s", kind, userID, accountID)
		}
		return func(context.Context) (string, error) { return "google-tok", nil }
	}
	at := googleContacts{token: token, base: google.URL + "/carddav/v1/principals/"}
	operator := &config.Config{}

	_, where, err := contactsSource(operator, store, secretstest.Keyring(t), nil, moxContacts{}, at)(context.Background(), auth.User{ID: "user-a"})
	if err != nil || where != (webmailapi.ContactsPlace{Kind: webmailapi.ContactsInEigenpost, AccessAccountID: "acct-1"}) {
		t.Fatalf("before access: %+v, %v", where, err)
	}

	store.account.ProviderScopes += " " + provider.GoogleContactsScope
	book, where, err := contactsSource(operator, store, secretstest.Keyring(t), nil, moxContacts{}, at)(context.Background(), auth.User{ID: "user-a"})
	if err != nil || where != (webmailapi.ContactsPlace{Kind: webmailapi.ContactsOnServer}) {
		t.Fatalf("after access: %+v, %v", where, err)
	}
	if list, err := book.List(context.Background()); err != nil || len(list) != 0 {
		t.Fatalf("List = %v, %v", list, err)
	}
	if asked != "REPORT /carddav/v1/principals/alice@gmail.com/lists/default/ Bearer google-tok" {
		t.Errorf("asked Google: %q", asked)
	}

	// Access taken back at Google: the ones kept here again, offering access again.
	for _, refusal := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		answer = refusal
		_, where, err = contactsSource(operator, store, secretstest.Keyring(t), nil, moxContacts{}, at)(context.Background(), auth.User{ID: "user-a"})
		if err != nil || where != (webmailapi.ContactsPlace{Kind: webmailapi.ContactsInEigenpost, AccessAccountID: "acct-1"}) {
			t.Errorf("%d from Google: %+v, %v", refusal, where, err)
		}
	}
	// So is a grant Google no longer renews.
	answer = http.StatusMultiStatus
	revoked := at
	revoked.token = func(string, string, string) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return "", provider.ErrInvalidGrant }
	}
	if _, where, err = contactsSource(operator, store, secretstest.Keyring(t), nil, moxContacts{}, revoked)(context.Background(), auth.User{ID: "user-a"}); err != nil || where.AccessAccountID != "acct-1" {
		t.Errorf("revoked grant: %+v, %v", where, err)
	}
	// Google down is only unreachable.
	answer = http.StatusServiceUnavailable
	if _, where, err = contactsSource(operator, store, secretstest.Keyring(t), nil, moxContacts{}, at)(context.Background(), auth.User{ID: "user-a"}); !errors.Is(err, contacts.ErrUnavailable) || errors.Is(err, contacts.ErrAccessRefused) || where.AccessAccountID != "" {
		t.Errorf("Google down: %+v, %v", where, err)
	}
}
