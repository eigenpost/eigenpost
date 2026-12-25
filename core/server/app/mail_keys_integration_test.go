//go:build integration

package app

import (
	"context"
	"errors"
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

// Auth and the webmail sign in to the mail server with keys the admin makes, one each, and a key the
// mail server no longer takes is replaced when its service asks.
func TestMailKeys_Integration(t *testing.T) {
	ctx := t.Context()
	srv := moxtest.New(t)
	pool := migrationstest.FreshSchemaPool(t)
	keyring := secretstest.Keyring(t)
	start := func(service Service, password config.Secret) (*Bundled, *changes.Notices) {
		t.Helper()
		b := &Bundled{Config: config.Bundled{AdminURL: srv.URL, AdminPassword: password}}
		if password != "" {
			var err error
			if b.Mox, err = mailadmin.NewMox(srv.URL, moxtest.Password); err != nil {
				t.Fatal(err)
			}
			b.Client = b.Mox
		}
		if err := b.UseKeys(service, keyring); err != nil {
			t.Fatal(err)
		}
		notices := changes.New(pool, slog.New(slog.DiscardHandler))
		b.UseDatabase(pool, notices)
		return b, notices
	}
	webmail, _ := start(Webmail, "")
	auth, _ := start(Auth, "")
	admin, heard := start(Admin, moxtest.Password)

	if _, err := webmail.Client.Domains(ctx); err == nil {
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
			_, err := webmail.Client.Domains(ctx)
			_, authErr := auth.Client.Domains(ctx)
			if err = errors.Join(err, authErr); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %v", when, err)
			}
		}
	}
	works("after the admin started")
	for range 3 {
		srv.Expire() // all sign in again
		works("after the mail server restarted")
	}
	for _, function := range []string{"WebmailKeyCreate", "AuthKeyCreate"} {
		if n := srv.Calls(function); n != 1 {
			t.Errorf("%s: made %d keys, want 1", function, n)
		}
	}
	if err := webmail.Client.SetPassword(ctx, "anyone", "taken-over-password"); !errors.Is(err, mailadmin.ErrForbidden) {
		t.Errorf("the webmail setting a password = %v, want ErrForbidden", err)
	}

	// As after a backup of the mail server is put back: the key stored is none of its own. The
	// administrator's client signs in anew first, so only calls that make a key are counted.
	if _, err := admin.Mox.Domains(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Mox.NewWebmailKey(ctx); err != nil {
		t.Fatal(err)
	}
	works("after the key was replaced")
	if n := srv.Calls("WebmailKeyCreate"); n != 3 {
		t.Errorf("made %d keys, want one more and the one that replaced it", n)
	}
}
