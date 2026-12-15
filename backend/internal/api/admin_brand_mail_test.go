package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/brand"
	"github.com/eigenpost/webmail/backend/internal/config"
)

// brandMailAuth lets adminID in, and sends the test to alice as the accounts do.
type brandMailAuth struct{}

func (brandMailAuth) RequireAdministrator(_ context.Context, userID string) error {
	if userID != adminID {
		return auth.ErrNotAdministrator
	}
	return nil
}

func (brandMailAuth) TestSystemMail(ctx context.Context, _ string, mailer auth.SystemMailer) error {
	return mailer.SendSystemMail(ctx, "alice@example.com", auth.SystemMessage{Kind: "test", Account: "alice@example.com"})
}

// localBrandMail renders here and keeps what it sends.
type localBrandMail struct{ sent []auth.SystemMessage }

func (*localBrandMail) MailKinds() []string { return auth.MailKinds() }

func (*localBrandMail) PreviewMail(_ context.Context, kind, lang string, values map[string]string, b *config.Brand) (auth.RenderedMail, error) {
	return auth.RenderSystemMail(kind, lang, values, auth.MailLook{Name: b.Name})
}

func (m *localBrandMail) SampleSender(kind, lang string, values map[string]string, b *config.Brand) auth.SystemMailer {
	return mailerFunc(func(_ context.Context, to string, given auth.SystemMessage) error {
		msg, err := auth.NewSystemMessage(kind, lang, values)
		msg.Account, msg.Look = given.Account, &auth.MailLook{Name: b.Name}
		m.sent = append(m.sent, msg)
		return err
	})
}

type mailerFunc func(ctx context.Context, to string, msg auth.SystemMessage) error

func (f mailerFunc) SendSystemMail(ctx context.Context, to string, msg auth.SystemMessage) error {
	return f(ctx, to, msg)
}

func TestBrandMail(t *testing.T) {
	store := brand.NewStore(mustParseConfig(t, fileBrandConfig))
	if err := store.Open(context.Background(), newMemoryBrandRows()); err != nil {
		t.Fatal(err)
	}
	id, err := store.Create(context.Background(), brand.Row{Name: "Net Co", Language: "de"})
	if err != nil {
		t.Fatal(err)
	}
	mailer := &localBrandMail{}
	h := NewBrandMailHandlers(BrandMail{Auth: brandMailAuth{}, Brands: store, Mailer: mailer})
	post := func(user, path, body string) (int, map[string]any) {
		status, out, _ := serveAs(t, h, user, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		return status, out
	}
	base := "/api/v1/admin/brands/" + id + "/mail"

	if status, body := post("someone-else", base+"/preview", `{"kind":"reset"}`); status != http.StatusForbidden {
		t.Errorf("non-administrator = %d %v", status, body)
	}
	status, body, _ := serveAs(t, h, adminID, httptest.NewRequest(http.MethodGet, base, nil))
	if status != http.StatusOK || len(body["kinds"].([]any)) != len(auth.MailKinds()) {
		t.Fatalf("kinds = %d %v", status, body)
	}

	// The brand's language unless one is asked for, in the brand's look, with
	// sample values.
	status, body = post(adminID, base+"/preview", `{"kind":"reset"}`)
	want, err := auth.RenderSystemMail("reset", "de", samplesFor("reset"), auth.MailLook{Name: "Net Co"})
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK || body["subject"] != want.Subject || body["text"] != want.Text || body["html"] != want.HTML {
		t.Fatalf("preview = %d %v", status, body)
	}
	if status, body = post(adminID, base+"/preview", `{"kind":"reset","language":"fr-CA"}`); status != http.StatusOK || !strings.Contains(body["html"].(string), `lang="fr"`) {
		t.Fatalf("preview in French = %d %v", status, body)
	}

	for _, tc := range []struct{ body, field string }{
		{`{"kind":"nonsense"}`, "kind"},
		{`{"kind":"reset","language":"xx"}`, "language"},
	} {
		if status, body := post(adminID, base+"/preview", tc.body); status != http.StatusBadRequest || body["field"] != tc.field {
			t.Errorf("%s = %d %v", tc.body, status, body)
		}
	}
	if status, body := post(adminID, "/api/v1/admin/brands/none/mail/preview", `{"kind":"reset"}`); status != http.StatusNotFound || body["error"] != "not_found" {
		t.Errorf("unknown brand = %d %v", status, body)
	}

	// Sent to the administrator in place of the test message, in the brand.
	if status, body := post(adminID, base+"/send", `{"kind":"invitation"}`); status != http.StatusNoContent {
		t.Fatalf("send = %d %v", status, body)
	}
	if len(mailer.sent) != 1 || mailer.sent[0].Kind != "invitation" || mailer.sent[0].Account != "alice@example.com" || mailer.sent[0].Look.Name != "Net Co" {
		t.Fatalf("sent %+v", mailer.sent)
	}
}
