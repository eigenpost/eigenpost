package app

import (
	"context"
	"log/slog"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/core/server/smtp"
)

// systemMailer sends Eigenpost's own mail through the sender in force at each
// send, the admin app's over the file's, so a change needs no restart.
type systemMailer struct {
	cfg       *config.Config
	settings  *settings.Store
	client    *smtp.Client
	dialFor   auth.DialPolicy
	brandLook func(address string) auth.MailLook
	// domains sends mail about a domain's mailboxes from its own noreply, on
	// the bundled server; nil without one.
	domains *domainSender
	// server, when set, is the bundled server, which makes and sends all of
	// it instead.
	Server *ServerMail
}

// NewSystemMailer sends Eigenpost's own mail. The sender is read at each
// send, so the admin app can set it up, change it or take it away without a
// restart. brandFor gives the brand of the person signing in with an
// address; store keeps the sender's password; domains sends from the bundled
// server's domains' own noreply, nil without one.
func NewSystemMailer(cfg *config.Config, dialFor auth.DialPolicy, logger *slog.Logger, brandFor func(address string) *config.Brand, store *settings.Store, domains *domainSender) *systemMailer {
	return &systemMailer{
		cfg: cfg, settings: store, client: &smtp.Client{Logger: logger}, dialFor: dialFor,
		brandLook: func(address string) auth.MailLook {
			return MailLook(brandFor(address), cfg.WebmailFor(DomainOf(address)))
		},
		domains: domains,
	}
}

// MailOn implements auth.SwitchableMailer.
func (m *systemMailer) MailOn() bool {
	_, ok := m.cfg.SystemMailbox()
	return ok
}

// SendSystemMail implements auth.SystemMailer.
func (m *systemMailer) SendSystemMail(ctx context.Context, to string, msg auth.SystemMessage) error {
	mailbox, ok := m.cfg.SystemMailbox()
	if !ok {
		return auth.ErrSystemMailOff
	}
	if m.Server != nil {
		return m.Server.send(ctx, to, msg, "")
	}
	if sent, err := m.sendFromDomain(ctx, mailbox, to, msg); sent {
		return err
	}
	secret, err := m.settings.SystemMailPassword()
	if err != nil {
		return err
	}
	return m.send(ctx, mailbox, secret, m.settings.SystemMailToken(), to, msg)
}

// SendInvitationMail implements auth.InvitationMailer: from the noreply of the
// mailbox's own domain when it has one, else from the invitation
// sender on the system mail's server when one is set, else from the system
// mailbox. A failure from the invitation sender stays one: the mail isn't
// tried again from the other address.
func (m *systemMailer) SendInvitationMail(ctx context.Context, to string, msg auth.SystemMessage) error {
	mailbox, ok := m.cfg.SystemMailbox()
	if !ok {
		return auth.ErrSystemMailOff
	}
	if m.Server != nil {
		return m.Server.send(ctx, to, msg, "")
	}
	if sent, err := m.sendFromDomain(ctx, mailbox, to, msg); sent {
		return err
	}
	sender, ok := mailbox.InvitationSender()
	if !ok {
		secret, err := m.settings.SystemMailPassword()
		if err != nil {
			return err
		}
		return m.send(ctx, mailbox, secret, m.settings.SystemMailToken(), to, msg)
	}
	secret, err := m.settings.InvitationMailPassword()
	if err != nil {
		return err
	}
	return m.send(ctx, sender, secret, m.settings.InvitationMailToken(), to, msg)
}

// send sends msg from sender, which signs in with secret.
func (m *systemMailer) send(ctx context.Context, sender config.SystemMail, secret string, token bool, to string, msg auth.SystemMessage) error {
	mailer := &auth.SMTPSystemMailer{
		Client: m.client,
		Config: smtp.SMTPConfig{
			Host:      sender.Server.Host,
			Port:      sender.Server.Port,
			TLSMode:   imap.TLSMode(sender.Server.TLS),
			Username:  sender.Username,
			Secret:    secret,
			TokenAuth: token,
			Dial:      m.dialFor(sender.Server.Host),
		},
		From:      sender.From,
		BrandLook: m.brandLook,
	}
	return mailer.SendSystemMail(ctx, to, msg)
}

// bundledDomains reports whether the bundled server serves a domain; nil
// without one.
func bundledDomains(cfg *config.Config, resolver *discovery.Resolver) func(domain string) bool {
	if _, ok := cfg.Bundled(); !ok {
		return nil
	}
	return resolver.ServesBundled
}

func DomainOf(address string) string {
	_, domain, _ := strings.Cut(address, "@")
	return strings.ToLower(domain)
}
