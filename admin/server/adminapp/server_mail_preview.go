package adminapp

import (
	"context"
	"slices"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
)

// brandMail makes the brand editor's mail preview as the install makes
// mail: by the bundled server when it makes it, else here.
type brandMail struct {
	server *app.ServerMail
	// mailer is the install's sender of system mail.
	mailer auth.SystemMailer
	// cfg gives the webmail address a brand's samples link to: the default.
	cfg *config.Config
}

// MailKinds implements api.BrandMailer.
func (b brandMail) MailKinds() []string {
	kinds := auth.MailKinds()
	if b.server != nil {
		kinds = append(kinds, app.ServerOnlyKinds...)
		slices.Sort(kinds)
	}
	return kinds
}

// PreviewMail implements api.BrandMailer.
func (b brandMail) PreviewMail(ctx context.Context, kind, lang string, values map[string]string, brand *config.Brand) (auth.RenderedMail, error) {
	if b.server != nil {
		return b.server.Preview(ctx, kind, lang, values, app.MailLook(brand, b.cfg.Webmail()))
	}
	return auth.RenderSystemMail(kind, lang, values, app.MailLook(brand, b.cfg.Webmail()))
}

// SampleSender implements api.BrandMailer.
func (b brandMail) SampleSender(kind, lang string, values map[string]string, brand *config.Brand) auth.SystemMailer {
	return sampleSender{b: b, kind: kind, lang: lang, values: values, look: app.MailLook(brand, b.cfg.Webmail())}
}

// sampleSender sends a sample of one kind in place of the message it is
// given, to that message's recipient, about its account.
type sampleSender struct {
	b      brandMail
	kind   string
	lang   string
	values map[string]string
	look   auth.MailLook
}

// SendSystemMail implements auth.SystemMailer.
func (s sampleSender) SendSystemMail(ctx context.Context, to string, given auth.SystemMessage) error {
	// The server makes the message from its kind and values alone.
	msg := auth.SystemMessage{Kind: s.kind, Values: s.values, Lang: s.lang}
	if s.b.server == nil {
		var err error
		if msg, err = auth.NewSystemMessage(s.kind, s.lang, s.values); err != nil {
			return err
		}
	}
	msg.Account, msg.Look = given.Account, &s.look
	return s.b.mailer.SendSystemMail(ctx, to, msg)
}
