package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/brand"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/i18n"
	"github.com/eigenpost/eigenpost/core/server/identity"
)

// BrandMailer makes system mail in a brand's look as the install does: the
// bundled server on its own install, the webmail elsewhere.
type BrandMailer interface {
	// MailKinds are the kinds it makes, sorted.
	MailKinds() []string
	// PreviewMail renders kind in lang from values, in b's look.
	PreviewMail(ctx context.Context, kind, lang string, values map[string]string, b *config.Brand) (auth.RenderedMail, error)
	// SampleSender sends kind in lang from values, in b's look, instead of
	// the message it is given, to its recipient about its account: so the
	// system mail test, which finds the administrator's address, sends it.
	SampleSender(kind, lang string, values map[string]string, b *config.Brand) auth.SystemMailer
}

// BrandMailAuth is what the mail preview asks of the accounts.
type BrandMailAuth interface {
	AdminCheck
	SystemMailTester
}

// BrandMail is what the brand editor's mail preview acts on.
type BrandMail struct {
	Auth   BrandMailAuth
	Brands *brand.Store
	Mailer BrandMailer
	sends  *auth.Limiter
}

// BrandMailRoutes are the patterns NewBrandMailHandlers serves.
var BrandMailRoutes = []string{
	"GET /api/v1/admin/brands/{id}/mail",
	"POST /api/v1/admin/brands/{id}/mail/preview",
	"POST /api/v1/admin/brands/{id}/mail/send",
}

// NewBrandMailHandlers serves the mail preview of a brand: the kinds of
// system mail, one rendered as its recipient reads it, and one sent to the
// administrator. Contract: docs/api/system-mail.md.
func NewBrandMailHandlers(d BrandMail) http.Handler {
	d.sends = auth.NewLimiter(systemMailTestLimit)
	mux := http.NewServeMux()
	mux.Handle(BrandMailRoutes[0], adminOnly(d.Auth, d.kinds))
	mux.Handle(BrandMailRoutes[1], adminOnly(d.Auth, d.preview))
	mux.Handle(BrandMailRoutes[2], adminOnly(d.Auth, d.send))
	return mux
}

// mailSamples are the values a preview shows: examples, never a real link
// or code.
var mailSamples = map[string]string{
	"link":    "https://mail.example.com/#token=sample",
	"mailbox": "alex@example.com",
	"address": "alex@example.com",
	"code":    "123456",
	"name":    "Phone",
}

// samplesFor are kind's sample values.
func samplesFor(kind string) map[string]string {
	values := make(map[string]string, len(mailSamples)+2)
	for k, v := range mailSamples {
		values[k] = v
	}
	switch kind {
	case "recoveryAddressChanged":
		values["address"] = "a***@example.net"
	case "newSignIn", "factorAdded", "factorRemoved", "appPasswordCreated":
		values["device"], values["ip"] = "Firefox on Linux", "192.0.2.10"
	case "newVersion":
		values["version"], values["link"] = "0.18.0", "https://github.com/eigenpost/eigenpost/releases"
	}
	return values
}

func (d BrandMail) kinds(w http.ResponseWriter, r *http.Request, _ string) {
	if _, ok := d.Brands.Listed(r.PathValue("id")); !ok {
		writeBrandError(w, r, brand.ErrNoBrand)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"kinds": d.Mailer.MailKinds()})
}

// mailRequest reads the brand, kind and language of a preview or send;
// false after answering a refusal.
func (d BrandMail) mailRequest(w http.ResponseWriter, r *http.Request) (b *config.Brand, kind, lang string, ok bool) {
	listed, ok := d.Brands.Listed(r.PathValue("id"))
	if !ok {
		writeBrandError(w, r, brand.ErrNoBrand)
		return nil, "", "", false
	}
	var body struct {
		Kind     string `json:"kind"`
		Language string `json:"language"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return nil, "", "", false
	}
	known := false
	for _, k := range d.Mailer.MailKinds() {
		known = known || k == body.Kind
	}
	if !known {
		api.WriteInvalid(w, "kind", "Not a kind of system mail.")
		return nil, "", "", false
	}
	lang = i18n.Choose("", listed.Brand.Language)
	if body.Language != "" {
		code, ok := i18n.Match(body.Language)
		if !ok {
			api.WriteInvalid(w, "language", "Not a language mail is written in.")
			return nil, "", "", false
		}
		lang = code
	}
	return listed.Brand, body.Kind, lang, true
}

func (d BrandMail) preview(w http.ResponseWriter, r *http.Request, _ string) {
	b, kind, lang, ok := d.mailRequest(w, r)
	if !ok {
		return
	}
	m, err := d.Mailer.PreviewMail(r.Context(), kind, lang, samplesFor(kind), b)
	if err != nil {
		writeBrandMailError(w, r, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, m)
}

func (d BrandMail) send(w http.ResponseWriter, r *http.Request, adminID string) {
	b, kind, lang, ok := d.mailRequest(w, r)
	if !ok {
		return
	}
	// Every send counts: each is real mail.
	if _, wait, ok := d.sends.Acquire("brandMail:" + adminID); !ok {
		api.WriteTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), systemMailTestTimeout)
	defer cancel()
	err := d.Auth.TestSystemMail(ctx, adminID, d.Mailer.SampleSender(kind, lang, samplesFor(kind), b))
	if err != nil {
		writeBrandMailError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeBrandMailError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrNotAdministrator):
		api.WriteMailAdminError(w, r, err)
	case errors.Is(err, auth.ErrSystemMailOff):
		api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported", "message": "not set up on this server"})
	case errors.Is(err, identity.ErrUnavailable):
		api.WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "mail_server_unavailable", "message": "The mail server didn't answer."})
	case systemMailStage(err) != "" && r.Context().Err() == nil:
		stage := systemMailStage(err)
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "system_mail_failed", "stage": stage, "message": systemMailStageMessages[stage]})
	default:
		api.WriteInternalError(w, r, err)
	}
}
