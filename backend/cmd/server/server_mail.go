package main

import (
	"cmp"
	"context"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/i18n"
	"github.com/eigenpost/webmail/backend/internal/identity"
)

// serverMail has the bundled server make and send Eigenpost's own mail: it
// renders each message in the person's language and the look of their
// address's brand, which serverMail hands it at start and when they change,
// and sends it from the domain's sender. The server sends its own security
// alerts the same way.
type serverMail struct {
	client   *identity.Client
	cfg      *config.Config
	brandsOf func() map[string]*config.Brand
	// imapHost is the bundled server's, whose mailboxes' languages it keeps.
	imapHost string
	logger   *slog.Logger

	// looksMu keeps hand-overs in order, so the last one holds the latest looks.
	looksMu sync.Mutex
	mu      sync.Mutex
	pool    *pgxpool.Pool // nil until the database is open
}

// serverOnlyKinds are the kinds of mail the bundled server makes that the
// webmail doesn't: its own alerts. Contract: docs/api/system-mail.md.
var serverOnlyKinds = []string{"newSignIn", "factorAdded", "factorRemoved", "factorsReset", "appPasswordCreated"}

// handOverTimeout bounds one hand-over of looks or languages.
const handOverTimeout = 30 * time.Second

// serverMail is the bundled server's maker of system mail, nil without its
// identity service.
func (b *bundledServer) serverMail() *serverMail {
	if b == nil {
		return nil
	}
	return b.mail
}

// send has the server make msg and send it to to; from, when set, is the
// sender to use, an address on the server.
func (m *serverMail) send(ctx context.Context, to string, msg auth.SystemMessage, from string) error {
	req := identity.SystemMail{Kind: msg.Kind, To: to, Account: msg.Account, Language: msg.Lang, Values: msg.Values, From: from}
	if msg.Look != nil {
		req.Look = msg.Look
	}
	return m.client.SendSystemMail(ctx, req)
}

// preview has the server render kind in lang and look, without sending it.
func (m *serverMail) preview(ctx context.Context, kind, lang string, values map[string]string, look auth.MailLook) (auth.RenderedMail, error) {
	r, err := m.client.PreviewSystemMail(ctx, identity.SystemMail{Kind: kind, Language: lang, Values: values, Look: look})
	return auth.RenderedMail(r), err
}

// serverLook is a brand's look as the server keeps it: the look, and the
// language the brand suggests.
type serverLook struct {
	auth.MailLook
	Language string `json:"language,omitempty"`
}

// handOverLooks hands the server every brand's look and the System emails
// sender, in the background. A failure is logged; the next change or start
// tries again, and the server makes mail in the default look meanwhile.
func (m *serverMail) handOverLooks() {
	if m == nil {
		return
	}
	go func() {
		m.looksMu.Lock()
		defer m.looksMu.Unlock()
		looks := identity.MailLooks{Default: serverLook{MailLook: auth.MailLook{Name: "Mail"}}, Looks: map[string]any{}}
		if sender, ok := m.cfg.SystemMailbox(); ok {
			if a, err := mail.ParseAddress(sender.From); err == nil {
				looks.From = a.Address
				looks.Default = serverLook{MailLook: auth.MailLook{Name: cmp.Or(a.Name, "Mail")}}
			}
		}
		for key, b := range m.brandsOf() {
			// A key is an address or a domain.
			domain := key[strings.LastIndexByte(key, '@')+1:]
			looks.Looks[key] = serverLook{MailLook: mailLook(b, m.cfg.WebmailFor(domain)), Language: b.Language}
		}
		ctx, cancel := context.WithTimeout(context.Background(), handOverTimeout)
		defer cancel()
		if err := m.client.SetMailLooks(ctx, looks); err != nil {
			m.logger.Error("could not hand the brand looks of system mail to the mail server; it uses the default look", "error", err)
		}
	}()
}

// useDatabase hands the server the language of every person with a mailbox
// on it, in the background, and keeps pool for later hand-overs.
func (m *serverMail) useDatabase(pool *pgxpool.Pool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.pool = pool
	m.mu.Unlock()
	go m.handOverLanguages("")
}

// languageChanged hands the server userID's language, in the background, as
// their choices change.
func (m *serverMail) languageChanged(userID string) {
	if m == nil {
		return
	}
	go m.handOverLanguages(userID)
}

// handOverLanguages hands the server the language of each of userID's
// mailboxes on it, or of everyone's for "": their choice if shipped, else
// none, so the brand's applies. A failure is logged; the next change or
// start tries again.
func (m *serverMail) handOverLanguages(userID string) {
	m.mu.Lock()
	pool := m.pool
	m.mu.Unlock()
	if pool == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), handOverTimeout)
	defer cancel()
	rows, err := pool.Query(ctx, `
		SELECT a.imap_username, COALESCE(p.prefs->>'language', '')
		FROM mail_accounts a LEFT JOIN user_preferences p ON p.user_id = a.owner_user_id
		WHERE lower(a.imap_host) = lower($1) AND ($2 = '' OR a.owner_user_id::text = $2)`, m.imapHost, userID)
	if err != nil {
		m.logger.Error("could not read languages to hand to the mail server", "error", err)
		return
	}
	languages := map[string]string{}
	for rows.Next() {
		var address, tag string
		if err := rows.Scan(&address, &tag); err != nil {
			rows.Close()
			m.logger.Error("could not read languages to hand to the mail server", "error", err)
			return
		}
		code, _ := i18n.Match(tag)
		languages[strings.ToLower(address)] = code
	}
	if err := rows.Err(); err != nil {
		m.logger.Error("could not read languages to hand to the mail server", "error", err)
		return
	}
	if len(languages) == 0 {
		return
	}
	if err := m.client.SetMailLanguages(ctx, languages); err != nil {
		m.logger.Error("could not hand languages to the mail server; its mail uses the brand's language", "error", err)
	}
}

// serverSender sends through the server from one address on it, for the
// System emails test of a sender there.
type serverSender struct {
	mail *serverMail
	from string
}

// SendSystemMail implements auth.SystemMailer.
func (s serverSender) SendSystemMail(ctx context.Context, to string, msg auth.SystemMessage) error {
	return s.mail.send(ctx, to, msg, s.from)
}

// brandMail makes the brand editor's mail preview as the install makes
// mail: by the bundled server when it makes it, else here.
type brandMail struct {
	server *serverMail
	// mailer is the install's sender of system mail.
	mailer auth.SystemMailer
	// cfg gives the webmail address a brand's samples link to: the default.
	cfg *config.Config
}

// MailKinds implements api.BrandMailer.
func (b brandMail) MailKinds() []string {
	kinds := auth.MailKinds()
	if b.server != nil {
		kinds = append(kinds, serverOnlyKinds...)
		slices.Sort(kinds)
	}
	return kinds
}

// PreviewMail implements api.BrandMailer.
func (b brandMail) PreviewMail(ctx context.Context, kind, lang string, values map[string]string, brand *config.Brand) (auth.RenderedMail, error) {
	if b.server != nil {
		return b.server.preview(ctx, kind, lang, values, mailLook(brand, b.cfg.Webmail()))
	}
	return auth.RenderSystemMail(kind, lang, values, mailLook(brand, b.cfg.Webmail()))
}

// SampleSender implements api.BrandMailer.
func (b brandMail) SampleSender(kind, lang string, values map[string]string, brand *config.Brand) auth.SystemMailer {
	return sampleSender{b: b, kind: kind, lang: lang, values: values, look: mailLook(brand, b.cfg.Webmail())}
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
