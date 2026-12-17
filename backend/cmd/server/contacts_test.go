package main

import (
	"context"
	"testing"

	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/core/server/secrets/secretstest"
	"github.com/eigenpost/webmail/webmail/server/webmailapi"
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
			mox := moxContacts{accounts: store, creds: mailCredentials{bundledIMAPHost: "mox"}, url: "https://mox/dav/card/", moves: untouchedMoves{t}}
			if n, moved, err := mox.MoveContacts(context.Background(), "user-a"); n != 0 || moved || err != nil {
				t.Errorf("MoveContacts = %d, %v, %v; want nothing", n, moved, err)
			}
			_, where, err := contactsSource(operator, store, secretstest.Keyring(t), nil, mox)(context.Background(), auth.User{ID: "user-a"})
			if err != nil || where != webmailapi.ContactsInEigenpost {
				t.Errorf("contacts: %q, %v; want Eigenpost's own", where, err)
			}
		})
	}
}

func TestProviderAuthservID(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]string{
		"imap.gmail.com":        webmailapi.GoogleAuthservID,
		"Outlook.Office365.com": webmailapi.NoAuthservID,
		"imap-mail.outlook.com": webmailapi.NoAuthservID,
		"Mail.Example.org.":     "mail.example.org",
	} {
		if got := providerAuthservID(host); got != want {
			t.Errorf("providerAuthservID(%q) = %q, want %q", host, got, want)
		}
	}
}
