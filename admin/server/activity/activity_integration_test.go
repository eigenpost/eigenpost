//go:build integration

package activity

import (
	"context"
	"errors"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/migrations/migrationstest"
)

func TestLog_Integration(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	log := NewLog(pool)
	ctx := context.Background()
	alice := migrationstest.InsertUser(t, pool, "alice@example.org", true)
	bob := migrationstest.InsertUser(t, pool, "bob@example.org", true)

	for i := range 5 {
		who := alice
		if i%2 == 1 {
			who = bob
		}
		if err := log.RecordAdminActivity(ctx, who, "mailbox.add", "m"+string(rune('0'+i))+"@example.org"); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.RecordAdminActivity(ctx, alice, "", "x"); !errors.Is(err, ErrBadEntry) {
		t.Errorf("no action: %v", err)
	}
	if err := log.RecordAdminActivity(ctx, alice, "Not An Action", "x"); err == nil {
		t.Error("the table took a malformed action")
	}

	all, err := log.ListAdminActivity(ctx, Filter{}, 0, 3)
	if err != nil || len(all) != 3 || all[0].Target != "m4@example.org" || all[0].UserAddress != "alice@example.org" || all[1].UserID != bob {
		t.Fatalf("newest = %+v, %v", all, err)
	}
	rest, err := log.ListAdminActivity(ctx, Filter{}, all[2].ID, 3)
	if err != nil || len(rest) != 2 || rest[1].Target != "m0@example.org" {
		t.Errorf("next page = %+v, %v", rest, err)
	}
	bobs, err := log.ListAdminActivity(ctx, Filter{UserID: bob}, 0, 10)
	if err != nil || len(bobs) != 2 {
		t.Errorf("bob's = %+v, %v", bobs, err)
	}
	if none, err := log.ListAdminActivity(ctx, Filter{UserID: "not-an-id"}, 0, 10); err != nil || len(none) != 0 {
		t.Errorf("malformed user = %+v, %v", none, err)
	}

	// The domain filter takes the domain itself and addresses at it, not
	// another domain ending the same, and pages by what it matches.
	for _, target := range []string{"example.net", "Carol@Example.net", "dave@sub.example.net", "erin@notexample.net", "42"} {
		if err := log.RecordAdminActivity(ctx, alice, "domain.add", target); err != nil {
			t.Fatal(err)
		}
	}
	net, err := log.ListAdminActivity(ctx, Filter{Domain: "example.net"}, 0, 1)
	if err != nil || len(net) != 1 || net[0].Target != "Carol@Example.net" {
		t.Fatalf("example.net, first page = %+v, %v", net, err)
	}
	net, err = log.ListAdminActivity(ctx, Filter{Domain: "example.net"}, net[0].ID, 10)
	if err != nil || len(net) != 1 || net[0].Target != "example.net" {
		t.Errorf("example.net, next page = %+v, %v", net, err)
	}
	if bobs, err := log.ListAdminActivity(ctx, Filter{UserID: bob, Domain: "example.net"}, 0, 10); err != nil || len(bobs) != 0 {
		t.Errorf("bob at example.net = %+v, %v", bobs, err)
	}

	if _, err := pool.Exec(ctx, `UPDATE admin_activity SET at = now() - interval '91 days' WHERE target = 'm0@example.org'`); err != nil {
		t.Fatal(err)
	}
	n, err := log.PruneActivity(ctx, Keep)
	if err != nil || n != 1 {
		t.Errorf("pruned %d, %v", n, err)
	}

}

// An action may name a sub-step after a second dot, as the system mail test
// does; the table still refuses one that names nothing after a dot.
func TestLog_Integration_SubStepActions(t *testing.T) {
	pool := migrationstest.FreshSchemaPool(t)
	log := NewLog(pool)
	ctx := context.Background()
	alice := migrationstest.InsertUser(t, pool, "alice@example.org", true)

	for _, action := range []string{"settings.systemMail.test", "dkim.rotate", "queue.holdRule.add"} {
		if err := log.RecordAdminActivity(ctx, alice, action, "example.org"); err != nil {
			t.Errorf("%s: %v", action, err)
		}
	}
	for _, action := range []string{"settings", "settings..test", "settings.systemMail.", "Settings.systemMail"} {
		if err := log.RecordAdminActivity(ctx, alice, action, "example.org"); err == nil {
			t.Errorf("the table took %q", action)
		}
	}
	all, err := log.ListAdminActivity(ctx, Filter{}, 0, 10)
	if err != nil || len(all) != 3 || all[2].Action != "settings.systemMail.test" {
		t.Errorf("entries = %+v, %v", all, err)
	}
}
