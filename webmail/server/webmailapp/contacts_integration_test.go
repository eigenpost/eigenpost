//go:build integration

package webmailapp

// Contacts on the test network's mox, as main wires them: a mailbox signed in
// with tokens keeps its address book in mox over CardDAV, the webmail and any
// other CardDAV client see the same one, and cards an import held for it are
// moved in at the first use.

import (
	"context"
	"testing"
	"time"

	"github.com/emersion/go-vcard"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/contacts"
	"github.com/eigenpost/eigenpost/webmail/server/datamove"
	"github.com/eigenpost/eigenpost/webmail/server/webmailapi"
)

func TestContactsOnMox_Integration(t *testing.T) {
	r := newIdentityRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	login, account := r.login(t, r.service(true), r.password)
	userID := login.Session.UserID
	device, err := r.moxBook(ctx, account)
	if err != nil {
		t.Skip("the test mox offers no CardDAV: " + err.Error())
	}

	held := vcard.Card{}
	held.SetValue(vcard.FieldFormattedName, "Held Harry")
	held.AddValue(vcard.FieldEmail, "harry@example.org")
	if err := contacts.HoldImported(ctx, r.pool, r.address, []contacts.Imported{{ID: "held-1", Card: held}}); err != nil {
		t.Fatal(err)
	}

	source := contactsSource(r.cfg, r.store, r.keyring, r.pool, newMoxContacts(r.cfg, r.store, r.creds, r.pool, datamove.NewStore(r.pool)), googleContacts{})
	book, where, err := source(ctx, auth.User{ID: userID})
	if err != nil || where.Kind != webmailapi.ContactsOnServer {
		t.Fatalf("source = %q, %v; want the server's", where, err)
	}
	dora, err := book.Save(ctx, contacts.New("Dora", []string{"dora@example.org"}, ""))
	if err != nil {
		t.Fatal(err)
	}

	// Another CardDAV client of the same mailbox, as a phone, sees both and changes one.
	list, err := device.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("over CardDAV: %+v, %v; want Dora and the held card", list, err)
	}
	for _, c := range list {
		if c.ID == dora.ID {
			if _, err := device.Save(ctx, c.WithEdits("Dora Explorer", c.Addresses, "")); err != nil {
				t.Fatal(err)
			}
		}
	}

	// The webmail shows the change, and the held card was moved in once.
	book, _, err = source(ctx, auth.User{ID: userID})
	if err != nil {
		t.Fatal(err)
	}
	list, err = book.List(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("in the webmail: %+v, %v", list, err)
	}
	names := map[string]bool{}
	for _, c := range list {
		names[c.Name] = true
	}
	if !names["Dora Explorer"] || !names["Held Harry"] {
		t.Errorf("in the webmail: %+v; want Dora's change and the held card", list)
	}
}
