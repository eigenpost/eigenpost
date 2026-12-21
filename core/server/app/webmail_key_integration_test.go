//go:build integration

package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/changes"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
	"github.com/eigenpost/eigenpost/core/server/secrets/secretstest"
)

// The webmail alone signs in to the mail server with the key the admin makes: the two share one, and
// a key the mail server no longer takes is replaced when the webmail asks.
func TestWebmailKey_Integration_SharedByTwoServices(t *testing.T) {
	ctx := t.Context()
	srv := moxtest.New(t)
	pool := migrationstest.FreshSchemaPool(t)
	keyring := secretstest.Keyring(t)
	service := func(password config.Secret) (*Bundled, *changes.Notices) {
		t.Helper()
		b := &Bundled{Config: config.Bundled{AdminURL: srv.URL, AdminPassword: password}}
		if password != "" {
			var err error
			if b.Mox, err = mailadmin.NewMox(srv.URL, moxtest.Password); err != nil {
				t.Fatal(err)
			}
		}
		if err := b.LimitWebmail(keyring); err != nil {
			t.Fatal(err)
		}
		notices := changes.New(pool, slog.New(slog.DiscardHandler))
		b.UseDatabase(pool, notices)
		return b, notices
	}
	webmail, _ := service("")
	admin, heard := service(moxtest.Password)

	if _, err := webmail.Webmail.Domains(ctx); err == nil {
		t.Fatal("the webmail got in before the admin made its key")
	}
	if webmail.Server() != nil {
		t.Error("the webmail alone has an administrator's client")
	}

	listening, stop := context.WithCancel(ctx)
	defer stop()
	go heard.Listen(listening)
	works := func(when string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			_, err := webmail.Webmail.Domains(ctx)
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %v", when, err)
			}
		}
		if _, err := admin.Webmail.Domains(ctx); err != nil {
			t.Fatalf("%s, the admin's side: %v", when, err)
		}
	}
	works("after the admin started")
	for range 3 {
		srv.Expire() // both sign in again
		works("after the mail server restarted")
	}
	if n := srv.Calls("WebmailKeyCreate"); n != 1 {
		t.Errorf("made %d keys, want the two to share one", n)
	}

	// As after a backup of the mail server is put back: the key stored is none of its own. The
	// administrator's client signs in anew first, so only calls that make a key are counted.
	if _, err := admin.Mox.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Mox.NewWebmailKey(ctx, ""); err != nil {
		t.Fatal(err)
	}
	works("after the key was replaced")
	if n := srv.Calls("WebmailKeyCreate"); n != 3 {
		t.Errorf("made %d keys, want one more and the one that replaced it", n)
	}
}
