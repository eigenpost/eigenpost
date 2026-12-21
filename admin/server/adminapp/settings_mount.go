package adminapp

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"strings"

	"github.com/eigenpost/eigenpost/admin/server/adminapi"
	"github.com/eigenpost/eigenpost/admin/server/dnspub"
	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/access"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/core/server/smtp"
	"github.com/eigenpost/eigenpost/core/server/turnstile"
)

// trialSender makes the sender the system mail test tries, before it is
// kept. A host the operator configuration names is dialled as every send to
// it is; any other was named by the administrator, so, as for the mail
// server test, it may be on a private network. A sender on the bundled
// server is tried there, as it will send.
func trialSender(cfg *config.Config, dialFor auth.DialPolicy, brandFor func(address string) *config.Brand, logger *slog.Logger, bundled *app.Bundled) adminapi.SystemMailSenderFor {
	client := &smtp.Client{Logger: logger}
	return func(trial settings.SystemMailTrial) auth.SystemMailer {
		host := trial.Mailbox.Server.Host
		if server := bundled.ServerMail(); server != nil && strings.EqualFold(host, bundled.Config.SMTP.Host) {
			if from, err := mail.ParseAddress(trial.Mailbox.From); err == nil {
				return app.ServerSender{Mail: server, From: from.Address}
			}
		}
		var dial imap.DialFunc
		if cfg.TrustedHost(host) {
			dial = dialFor(host)
		}
		return &auth.SMTPSystemMailer{
			Client: client,
			Config: smtp.SMTPConfig{
				Host:      host,
				Port:      trial.Mailbox.Server.Port,
				TLSMode:   imap.TLSMode(trial.Mailbox.Server.TLS),
				Username:  trial.Mailbox.Username,
				Secret:    trial.Secret,
				TokenAuth: trial.Token,
				Dial:      dial,
			},
			From: trial.Mailbox.From,
			BrandLook: func(address string) auth.MailLook {
				return app.MailLook(brandFor(address), cfg.WebmailFor(app.DomainOf(address)))
			},
		}
	}
}

// systemMailChanged hands the bundled server its System emails sender again
// when it changes.
func systemMailChanged(server *app.ServerMail) func(key string) {
	return func(key string) {
		if key == config.KeySystemMail {
			server.HandOverLooks()
		}
	}
}

// lookupHost resolves a name's IPv4 and IPv6 addresses through the system's
// resolver, as the browsers reaching the admin host would.
func lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// mountSettings serves the admin app's settings and keys.
func mountSettings(mux *http.ServeMux, d settingsDeps) {
	var adminHosts, webmailHosts func(ctx context.Context, hosts []string) error
	var systemMailboxes *adminapi.BundledSystemMail
	if mox := d.bundled.Server(); mox != nil {
		adminHosts, webmailHosts = mox.SetAdminHosts, mox.SetWebmailHosts
		if b, ok := d.cfg.Bundled(); ok {
			systemMailboxes = &adminapi.BundledSystemMail{Server: mox, SMTP: b.SMTP}
		}
	}
	settingsHandler := d.requireUser(adminapi.NewSettingsAdminHandlers(adminapi.SettingsAdmin{
		Auth: d.service, Settings: d.settings, Activity: d.activity, Test: app.TestServer(d.logger),
		AdminHosts: adminHosts, WebmailHosts: webmailHosts, Changed: systemMailChanged(d.bundled.ServerMail()), Keys: d.keys,
		Discover: app.DiscoverServer(d.resolver), LookupHost: lookupHost, PublicAddresses: d.publicAddresses.Get,
		MailTest: d.service, SenderFor: trialSender(d.cfg, d.dialFor, d.brandFor, d.logger, d.bundled),
		Users: d.service, Access: &d.access,
		SystemMailboxes: systemMailboxes,
		DNSCheck:        dnsTokenCheck(d.bundled.Server()), DNSWrite: dnsWriteCheck(d.bundled.Server()), DNS: d.dns,
		HumanCheckTest: func(ctx context.Context, secret string) error {
			return turnstile.New("", secret).CheckSecret(ctx)
		},
	}))
	for _, pattern := range adminapi.SettingsAdminRoutes {
		mux.Handle(pattern, settingsHandler)
	}
}

// settingsDeps is what mountSettings needs from the rest of the server.
type settingsDeps struct {
	cfg      *config.Config
	service  auth.Service
	settings *settings.Store
	bundled  *app.Bundled
	resolver *discovery.Resolver
	// access is the rules deciding who may sign in, to refuse rules that
	// would refuse the administrator saving them.
	access      access.Evaluator
	activity    adminapi.ActivityLog
	keys        adminapi.KeysAdmin
	requireUser func(http.Handler) http.Handler
	logger      *slog.Logger
	// DialFor and brandFor are as every system mail is sent, for the test
	// of a sender.
	dialFor  auth.DialPolicy
	brandFor func(address string) *config.Brand
	// publicAddresses are the server's own, for the records an admin host needs.
	publicAddresses *publicaddr.Finder
	// dns publishes the records new admin hosts or a new provider need.
	dns *dnspub.Publisher
}

// listening reads where the bundled server takes connections, for its public
// addresses; nil without one.
func listening(b *app.Bundled) func(ctx context.Context) (publicaddr.Listening, error) {
	if b == nil {
		return nil
	}
	return func(ctx context.Context) (publicaddr.Listening, error) {
		l, err := b.Mox.Listening(ctx)
		if err != nil {
			return publicaddr.Listening{}, err
		}
		return publicaddr.Listening{Addresses: l.Addresses, Anywhere: l.Anywhere}, nil
	}
}
