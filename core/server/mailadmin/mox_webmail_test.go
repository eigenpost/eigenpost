package mailadmin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
)

// webmailClients are the administrator's client of a new server that serves
// example.org, and a webmail client made from it.
func webmailClients(t *testing.T) (*moxtest.Server, *mailadmin.Mox, *mailadmin.Mox) {
	t.Helper()
	srv := moxtest.New(t)
	admin, err := mailadmin.NewMox(srv.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.DomainAdd(context.Background(), "example.org", "jimmy", "jimmy"); err != nil {
		t.Fatal(err)
	}
	webmail, err := admin.Webmail(admin.NewWebmailKey)
	if err != nil {
		t.Fatal(err)
	}
	return srv, admin, webmail
}

func TestMox_Webmail(t *testing.T) {
	ctx := context.Background()
	srv, _, webmail := webmailClients(t)

	// Everything an invitation and a forgotten password need.
	if err := webmail.CreateMailbox(ctx, "sara@example.org", "a-long-password"); err != nil {
		t.Fatalf("CreateMailbox: %v", err)
	}
	if err := webmail.SetMailboxPassword(ctx, "sara@example.org", "another-password"); err != nil {
		t.Fatalf("SetMailboxPassword: %v", err)
	}
	if !srv.SignsIn("sara@example.org", "another-password") {
		t.Error("the mailbox doesn't sign in with its new password")
	}
	// And no more.
	if err := webmail.AccountRemove(ctx, "sara@example.org"); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("AccountRemove = %v, want ErrForbidden", err)
	}
	if _, _, err := webmail.Accounts(ctx); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("Accounts = %v, want ErrForbidden", err)
	}
	if n := srv.Calls("WebmailKeyCreate"); n != 1 {
		t.Errorf("made %d keys, want 1", n)
	}
}

func TestMox_WebmailTakesBackAnUnfinishedMailbox(t *testing.T) {
	ctx := context.Background()
	srv, _, webmail := webmailClients(t)
	srv.RefuseNext("SetPassword", "bad password")
	if err := webmail.CreateMailbox(ctx, "sara@example.org", "a-long-password"); err == nil {
		t.Fatal("CreateMailbox succeeded, want the refusal")
	}
	if exists, err := webmail.MailboxExists(ctx, "sara@example.org"); err != nil || exists {
		t.Errorf("MailboxExists = %v, %v; want the address free again", exists, err)
	}
}

func TestMox_WebmailKeyAgain(t *testing.T) {
	ctx := context.Background()
	srv, admin, webmail := webmailClients(t)
	if _, err := webmail.Domains(ctx); err != nil {
		t.Fatal(err)
	}

	// A restarted server forgets sessions and keeps the key.
	srv.Expire()
	if _, err := webmail.Domains(ctx); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	if n := srv.Calls("WebmailKeyCreate"); n != 1 {
		t.Errorf("made %d keys, want the first to serve still", n)
	}

	// A key replaced meanwhile is made again. The administrator's client signs
	// in anew first, so only calls that make a key are counted.
	if _, err := admin.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := admin.Webmail(admin.NewWebmailKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := webmail.Domains(ctx); err != nil {
		t.Fatalf("after the key was replaced: %v", err)
	}
	if n := srv.Calls("WebmailKeyCreate"); n != 3 {
		t.Errorf("made %d keys, want 3", n)
	}
}

// An older server has no webmail keys; people still sign in.
func TestMox_WebmailOlderServer(t *testing.T) {
	srv, _, webmail := webmailClients(t)
	srv.SetUpstream(true)
	if _, err := webmail.Domains(context.Background()); err != nil {
		t.Fatalf("Domains: %v", err)
	}
}
