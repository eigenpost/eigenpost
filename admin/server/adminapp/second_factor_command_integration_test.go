//go:build integration

package adminapp

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
)

func TestResetSecondFactor_Integration(t *testing.T) {
	ctx := context.Background()
	pool := migrationstest.FreshSchemaPool(t)
	store := auth.NewPostgresStore(pool)
	var asked []string
	atServer := func(_ context.Context, address string) error {
		asked = append(asked, address)
		return nil
	}
	for _, kind := range []string{auth.SignInPassword, auth.SignInEigenpost} {
		address := kind + "@example.org"
		user, account, err := store.CreateUserWithPrimaryAccount(ctx, auth.MailAccount{
			IMAPHost: "mail.example.org", IMAPPort: 993, IMAPTLSMode: imap.TLSModeTLS, IMAPUsername: address, IMAPSecretEncrypted: []byte("sealed"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE users SET sign_in_address = $2 WHERE id = $1`, user.ID, address); err != nil {
			t.Fatal(err)
		}
		if kind == auth.SignInEigenpost {
			if err := store.SwitchMailAccountToIdentity(ctx, user.ID, account.ID, []byte("sealed"), "sid", []byte("sealed")); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.UpsertTwoFactorCredential(ctx, auth.TwoFactorCredential{UserID: user.ID, TOTPSecretEncrypted: []byte("sealed")}); err != nil {
			t.Fatal(err)
		}
		if err := resetSecondFactor(ctx, store, atServer, " "+address); err != nil {
			t.Fatalf("%s: %v", address, err)
		}
		if _, ok, err := store.GetTwoFactorCredential(ctx, user.ID); err != nil || ok {
			t.Errorf("%s: two-factor still there: %v, %v", address, ok, err)
		}
	}
	if len(asked) != 1 || asked[0] != auth.SignInEigenpost+"@example.org" {
		t.Errorf("reset at the mail server for %v, want the one kept there", asked)
	}
	if err := resetSecondFactor(ctx, store, atServer, "nobody@example.org"); !errors.Is(err, auth.ErrUserNotFound) {
		t.Errorf("an unknown address = %v", err)
	}
}
