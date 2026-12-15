//go:build integration

package identity_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// The bundled server makes system mail as the webmail does: every shared
// vector, the looks and languages handed to it, and a message sent. On a real
// mox with its identity service.
func TestSystemMailOnServer_Integration(t *testing.T) {
	clientID := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_CLIENT")
	secret := os.Getenv("EIGENPOST_TEST_MOX_IDENTITY_SECRET")
	if clientID == "" || secret == "" {
		t.Skip("EIGENPOST_TEST_MOX_IDENTITY_CLIENT and _SECRET not set (make test-integration sets them, see compose.test.yaml)")
	}
	server := moxtest.Real(t)
	ctx := context.Background()
	client, err := identity.NewClient(server.IdentityURL(), clientID, secret)
	if err != nil {
		t.Fatal(err)
	}

	buf, err := os.ReadFile("../auth/testdata/system-mail-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Name     string            `json:"name"`
		Kind     string            `json:"kind"`
		Language string            `json:"language"`
		Values   map[string]string `json:"values"`
		Look     auth.MailLook     `json:"look"`
		Want     auth.RenderedMail `json:"want"`
	}
	if err := json.Unmarshal(buf, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors {
		got, err := client.PreviewSystemMail(ctx, identity.SystemMail{Kind: v.Kind, Language: v.Language, Values: v.Values, Look: v.Look})
		if err != nil {
			t.Fatalf("%s: %v", v.Name, err)
		}
		if auth.RenderedMail(got) != v.Want {
			t.Errorf("%s: the server renders %#v, want %#v", v.Name, got, v.Want)
		}
	}

	moxClient, err := mailadmin.NewMox(server.AdminURL, server.AdminPassword)
	if err != nil {
		t.Fatal(err)
	}
	domain := moxtest.Unique("m") + ".example.org"
	postmaster := moxtest.Unique("postmaster")
	if err := moxClient.DomainAdd(ctx, domain, postmaster, "postmaster"); err != nil {
		t.Fatal(err)
	}
	address := "gina@" + domain
	if err := moxClient.CreateMailbox(ctx, address, "Gina-password-one-1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, step := range []func() error{
			func() error { return moxClient.AccountRemove(ctx, address) },
			func() error { return moxClient.AddressRemove(ctx, "postmaster@"+domain) },
			func() error { return moxClient.DomainRemove(ctx, domain) },
			func() error { return moxClient.AccountRemove(ctx, postmaster) },
		} {
			if err := step(); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})

	// The domain's look and gina's language are handed over, then used.
	if err := client.SetMailLooks(ctx, identity.MailLooks{Default: auth.MailLook{Name: "Mail"}, Looks: map[string]any{domain: map[string]string{"name": "Gina Co", "language": "fr"}}}); err != nil {
		t.Fatal(err)
	}
	if err := client.SetMailLanguages(ctx, map[string]string{address: "de"}); err != nil {
		t.Fatal(err)
	}
	got, err := client.PreviewSystemMail(ctx, identity.SystemMail{Kind: "test", Account: address})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.HTML, ">Gina Co</td>") || !strings.Contains(got.HTML, `lang="de"`) {
		t.Fatalf("preview for gina: %s", got.HTML)
	}

	// Sent from the server, in that look.
	if err := client.SendSystemMail(ctx, identity.SystemMail{Kind: "test", To: address, Account: address}); err != nil {
		t.Fatal(err)
	}
}
