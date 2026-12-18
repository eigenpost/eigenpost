package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"strings"
	"time"

	"github.com/eigenpost/webmail/admin/server/adminapi"
	"github.com/eigenpost/webmail/admin/server/dnspub"
	"github.com/eigenpost/webmail/admin/server/publicaddr"
	"github.com/eigenpost/webmail/admin/server/setup"
	"github.com/eigenpost/webmail/core/server/access"
	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/core/server/discovery"
	"github.com/eigenpost/webmail/core/server/imap"
	"github.com/eigenpost/webmail/core/server/settings"
	"github.com/eigenpost/webmail/core/server/sieve"
	"github.com/eigenpost/webmail/core/server/smtp"
	"github.com/eigenpost/webmail/core/server/turnstile"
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
	server *serverMail
}

// newSystemMailer sends Eigenpost's own mail. The sender is read at each
// send, so the admin app can set it up, change it or take it away without a
// restart. brandFor gives the brand of the person signing in with an
// address; store keeps the sender's password; domains sends from the bundled
// server's domains' own noreply, nil without one.
func newSystemMailer(cfg *config.Config, dialFor auth.DialPolicy, logger *slog.Logger, brandFor func(address string) *config.Brand, store *settings.Store, domains *domainSender) *systemMailer {
	return &systemMailer{
		cfg: cfg, settings: store, client: &smtp.Client{Logger: logger}, dialFor: dialFor,
		brandLook: func(address string) auth.MailLook {
			return mailLook(brandFor(address), cfg.WebmailFor(domainOf(address)))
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
	if m.server != nil {
		return m.server.send(ctx, to, msg, "")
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
	if m.server != nil {
		return m.server.send(ctx, to, msg, "")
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

// trialSender makes the sender the system mail test tries, before it is
// kept. A host the operator configuration names is dialled as every send to
// it is; any other was named by the administrator, so, as for the mail
// server test, it may be on a private network. A sender on the bundled
// server is tried there, as it will send.
func trialSender(cfg *config.Config, dialFor auth.DialPolicy, brandFor func(address string) *config.Brand, logger *slog.Logger, bundled *bundledServer) adminapi.SystemMailSenderFor {
	client := &smtp.Client{Logger: logger}
	return func(trial settings.SystemMailTrial) auth.SystemMailer {
		host := trial.Mailbox.Server.Host
		if server := bundled.serverMail(); server != nil && strings.EqualFold(host, bundled.config.SMTP.Host) {
			if from, err := mail.ParseAddress(trial.Mailbox.From); err == nil {
				return serverSender{mail: server, from: from.Address}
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
				return mailLook(brandFor(address), cfg.WebmailFor(domainOf(address)))
			},
		}
	}
}

// systemMailChanged hands the bundled server its System emails sender again
// when it changes, then lets next hear of the change.
func systemMailChanged(server *serverMail, next func(ctx context.Context, key string) bool) func(ctx context.Context, key string) bool {
	return func(ctx context.Context, key string) bool {
		if key == config.KeySystemMail {
			server.handOverLooks()
		}
		return next(ctx, key)
	}
}

// serverTestTimeout bounds one server test.
const serverTestTimeout = 10 * time.Second

// testServer checks a mail server an administrator named, without signing
// in: IMAP answers with its capabilities, SMTP to EHLO, Sieve to its
// greeting when there is one. It names the first that failed, "" when none
// did. The administrator named the hosts, so private addresses are allowed,
// as for hosts the operator file names.
func testServer(logger *slog.Logger) adminapi.ServerTester {
	dial := (&net.Dialer{Timeout: serverTestTimeout}).DialContext
	return func(ctx context.Context, s config.Server) string {
		ctx, cancel := context.WithTimeout(ctx, serverTestTimeout)
		defer cancel()
		if err := imap.ProbeCapabilities(ctx, dial, s.IMAP.Host, s.IMAP.Port, imap.TLSMode(s.IMAP.TLS)); err != nil {
			logger.Info("mail server test: IMAP didn't answer", "host", s.IMAP.Host, "port", s.IMAP.Port, "error", err)
			return "imap"
		}
		if err := smtp.Probe(ctx, dial, s.SMTP.Host, s.SMTP.Port, imap.TLSMode(s.SMTP.TLS)); err != nil {
			logger.Info("mail server test: SMTP didn't answer", "host", s.SMTP.Host, "port", s.SMTP.Port, "error", err)
			return "smtp"
		}
		if s.Sieve != nil {
			if err := sieve.Probe(ctx, dial, s.Sieve.Host, s.Sieve.Port, imap.TLSMode(s.Sieve.TLS)); err != nil {
				logger.Info("mail server test: Sieve didn't answer", "host", s.Sieve.Host, "port", s.Sieve.Port, "error", err)
				return "sieve"
			}
		}
		return ""
	}
}

// findSieve looks for ManageSieve on an IMAP host given outright, on its
// usual port with STARTTLS.
func findSieve(ctx context.Context, imapHost string) *config.Endpoint {
	ctx, cancel := context.WithTimeout(ctx, discovery.SieveTimeout)
	defer cancel()
	e := config.Endpoint{Host: imapHost, Port: 4190, TLS: config.StartTLS}
	if err := sieve.Probe(ctx, (&net.Dialer{}).DialContext, e.Host, e.Port, imap.TLSMode(e.TLS)); err != nil {
		return nil
	}
	return &e
}

// discoverServer finds a domain's servers as sign-in does, Sieve included.
func discoverServer(resolver *discovery.Resolver) func(ctx context.Context, domain string) (config.Server, error) {
	return func(ctx context.Context, domain string) (config.Server, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		found, err := resolver.Discover(ctx, domain)
		if err != nil {
			return config.Server{}, err
		}
		s := config.Server{IMAP: found.IMAP, SMTP: found.SMTP, Username: config.UsernameEmail}
		if found.Username != "postmaster@"+domain {
			s.Username = config.UsernameLocalPart
		}
		if e, ok := resolver.Sieve(ctx, domain, found.IMAP.Host); ok {
			s.Sieve = &e
		}
		return s, nil
	}
}

// lookupHost resolves a name's IPv4 and IPv6 addresses through the system's
// resolver, as the browsers reaching the admin host would.
func lookupHost(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// setupSteps moves setup on as its screens are answered in the admin app,
// and reports whether this answer finished it.
func setupSteps(state *setup.Service, logger *slog.Logger) func(ctx context.Context, key string) bool {
	return func(ctx context.Context, key string) bool {
		if state == nil || !state.Needed() {
			return false
		}
		var finished bool
		var err error
		switch key {
		case config.KeyAccess:
			err = state.SignInSet(ctx)
		case config.KeyAdminHosts:
			finished, err = state.HostsSet(ctx)
		}
		if err != nil && !errors.Is(err, setup.ErrDone) {
			logger.Error("setup: could not move on", "error", err)
		}
		return finished && err == nil
	}
}

// adminHere decides which hosts get the admin app's pages: its own hosts, and
// every host while setup is to finish, so the setup link works at the mail
// host too.
func adminHere(cfg *config.Config, state *setup.Service) func(host string) bool {
	return func(host string) bool {
		if state != nil && state.Needed() {
			return true
		}
		return cfg.IsAdminHost(host)
	}
}

// mountSetup serves setup and the admin app's settings and keys.
func mountSetup(mux *http.ServeMux, d setupDeps) {
	setupHandler := adminapi.NewSetupHandlers(adminapi.Setup{
		State: d.state, Auth: d.service, Settings: d.settings,
		Bundled: d.bundled.setupServer(), BundledServer: d.bundled.mailServer(), RefreshBundled: d.refreshDomains,
		Discover: discoverServer(d.resolver), FindSieve: findSieve, Test: testServer(d.logger),
		Limiter: auth.NewLimiter(d.cfg.Limits().SignIn), SecureCookies: secureCookies(),
		PublicAddresses: d.publicAddresses.Get,
	})
	for _, pattern := range adminapi.SetupRoutes {
		mux.Handle(pattern, setupHandler)
	}
	mux.Handle(adminapi.SetupFinishRoute, d.requireUser(adminapi.NewSetupFinishHandler(adminapi.SetupFinish{
		Auth: d.service, State: d.state, Activity: d.activity,
	})))
	// Setup ends at the admin app's own address, where its session cookie
	// isn't sent; any administrator may move there signed in.
	handoff := adminapi.Handoff{
		Auth: d.service, AdminHosts: d.cfg.AdminHosts, IsAdminHost: d.cfg.IsAdminHost,
		SecureCookies: secureCookies(), TrustProxy: d.cfg.TrustedProxies(), Activity: d.activity,
	}
	mux.Handle(adminapi.HandoffBeginRoute, d.requireUser(adminapi.NewHandoffBeginHandler(handoff)))
	mux.Handle(adminapi.HandoffRedeemRoute, adminapi.NewHandoffRedeemHandler(handoff))
	var adminHosts, webmailHosts func(ctx context.Context, hosts []string) error
	var systemMailboxes *adminapi.BundledSystemMail
	if mox := d.bundled.server(); mox != nil {
		adminHosts, webmailHosts = mox.SetAdminHosts, mox.SetWebmailHosts
		if b, ok := d.cfg.Bundled(); ok {
			systemMailboxes = &adminapi.BundledSystemMail{Server: mox, SMTP: b.SMTP}
		}
	}
	settingsHandler := d.requireUser(adminapi.NewSettingsAdminHandlers(adminapi.SettingsAdmin{
		Auth: d.service, Settings: d.settings, Activity: d.activity, Test: testServer(d.logger),
		AdminHosts: adminHosts, WebmailHosts: webmailHosts, Changed: systemMailChanged(d.bundled.serverMail(), setupSteps(d.state, d.logger)), Keys: d.keys,
		Discover: discoverServer(d.resolver), LookupHost: lookupHost, PublicAddresses: d.publicAddresses.Get,
		MailTest: d.service, SenderFor: trialSender(d.cfg, d.dialFor, d.brandFor, d.logger, d.bundled),
		Users: d.service, Access: &d.access,
		SystemMailboxes: systemMailboxes,
		DNSCheck:        dnsTokenCheck(d.bundled.server()), DNSWrite: dnsWriteCheck(d.bundled.server()), DNS: d.dns,
		HumanCheckTest: func(ctx context.Context, secret string) error {
			return turnstile.New("", secret).CheckSecret(ctx)
		},
	}))
	for _, pattern := range adminapi.SettingsAdminRoutes {
		mux.Handle(pattern, settingsHandler)
	}
}

// setupDeps is what mountSetup needs from the rest of the server.
type setupDeps struct {
	cfg      *config.Config
	state    *setup.Service
	service  auth.Service
	settings *settings.Store
	bundled  *bundledServer
	resolver *discovery.Resolver
	// refreshDomains reads the bundled server's domains again, here and in the
	// other services.
	refreshDomains func(ctx context.Context) error
	// access is the rules deciding who may sign in, to refuse rules that
	// would refuse the administrator saving them.
	access      access.Evaluator
	activity    adminapi.ActivityLog
	keys        adminapi.KeysAdmin
	requireUser func(http.Handler) http.Handler
	logger      *slog.Logger
	// dialFor and brandFor are as every system mail is sent, for the test
	// of a sender.
	dialFor  auth.DialPolicy
	brandFor func(address string) *config.Brand
	// publicAddresses are the server's own, shown while the admin hosts are
	// set up.
	publicAddresses *publicaddr.Finder
	// dns publishes the records new admin hosts or a new provider need.
	dns *dnspub.Publisher
}

// bundledDomains reports whether the bundled server serves a domain; nil
// without one.
func bundledDomains(cfg *config.Config, resolver *discovery.Resolver) func(domain string) bool {
	if _, ok := cfg.Bundled(); !ok {
		return nil
	}
	return resolver.ServesBundled
}
