package mailadmin_test

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
)

// making has a limited client make its key itself, as the admin does for it.
func making(newKey func(context.Context) (string, error)) mailadmin.LimitedKey {
	return func(ctx context.Context, _ string) (string, error) { return newKey(ctx) }
}

// limitedClients are the administrator's client of a new server that serves
// example.org, and one with auth's key.
func limitedClients(t *testing.T) (*moxtest.Server, *mailadmin.Mox, *mailadmin.Mox) {
	t.Helper()
	srv := moxtest.New(t)
	admin, err := mailadmin.NewMox(srv.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.DomainAdd(context.Background(), "example.org", "jimmy", "jimmy"); err != nil {
		t.Fatal(err)
	}
	auth, err := mailadmin.NewLimited(srv.URL, making(admin.NewAuthKey))
	if err != nil {
		t.Fatal(err)
	}
	return srv, admin, auth
}

func TestMox_AuthKey(t *testing.T) {
	ctx := context.Background()
	srv, admin, auth := limitedClients(t)

	// Everything an invitation and a forgotten password need.
	if err := auth.CreateMailbox(ctx, "sara@example.org", "a-long-password"); err != nil {
		t.Fatalf("CreateMailbox: %v", err)
	}
	if err := auth.SetMailboxPassword(ctx, "sara@example.org", "another-password"); err != nil {
		t.Fatalf("SetMailboxPassword: %v", err)
	}
	if !srv.SignsIn("sara@example.org", "another-password") {
		t.Error("the mailbox doesn't sign in with its new password")
	}
	// And no more.
	if err := auth.AccountRemove(ctx, "sara@example.org"); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("AccountRemove = %v, want ErrForbidden", err)
	}
	if _, _, err := auth.Accounts(ctx); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("Accounts = %v, want ErrForbidden", err)
	}
	if n := srv.Calls("AuthKeyCreate"); n != 1 {
		t.Errorf("made %d keys, want 1", n)
	}

	// The webmail's key can't take a mailbox over, nor make one.
	webmail, err := mailadmin.NewLimited(srv.URL, making(admin.NewWebmailKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := webmail.Account(ctx, "sara@example.org"); err != nil {
		t.Errorf("Account with the webmail's key: %v", err)
	}
	if err := webmail.SetMailboxPassword(ctx, "sara@example.org", "taken-over-password"); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("SetMailboxPassword with the webmail's key = %v, want ErrForbidden", err)
	}
	if err := webmail.CreateMailbox(ctx, "eve@example.org", "a-long-password"); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("CreateMailbox with the webmail's key = %v, want ErrForbidden", err)
	}
}

func TestMox_AuthTakesBackAnUnfinishedMailbox(t *testing.T) {
	ctx := context.Background()
	srv, _, auth := limitedClients(t)
	srv.RefuseNext("SetPassword", "bad password")
	if err := auth.CreateMailbox(ctx, "sara@example.org", "a-long-password"); err == nil {
		t.Fatal("CreateMailbox succeeded, want the refusal")
	}
	if exists, err := auth.MailboxExists(ctx, "sara@example.org"); err != nil || exists {
		t.Errorf("MailboxExists = %v, %v; want the address free again", exists, err)
	}
}

func TestMox_KeyAgain(t *testing.T) {
	ctx := context.Background()
	srv, admin, auth := limitedClients(t)
	if _, err := auth.Domains(ctx); err != nil {
		t.Fatal(err)
	}

	// A restarted server forgets sessions and keeps the key.
	srv.Expire()
	if _, err := auth.Domains(ctx); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	if n := srv.Calls("AuthKeyCreate"); n != 1 {
		t.Errorf("made %d keys, want the first to serve still", n)
	}

	// A key replaced meanwhile is made again. The administrator's client signs
	// in anew first, so only calls that make a key are counted.
	if _, err := admin.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	other, err := mailadmin.NewLimited(srv.URL, making(admin.NewAuthKey))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Domains(ctx); err != nil {
		t.Fatalf("after the key was replaced: %v", err)
	}
	if n := srv.Calls("AuthKeyCreate"); n != 3 {
		t.Errorf("made %d keys, want 3", n)
	}
}
