package adminapp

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

	"github.com/eigenpost/eigenpost/admin/server/adminapi"
	"github.com/eigenpost/eigenpost/admin/server/dnspub"
	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/admin/server/setup"
	"github.com/eigenpost/eigenpost/core/server/access"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/core/server/sieve"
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
// when it changes, then lets next hear of the change.
func systemMailChanged(server *app.ServerMail, next func(ctx context.Context, key string) bool) func(ctx context.Context, key string) bool {
	return func(ctx context.Context, key string) bool {
		if key == config.KeySystemMail {
			server.HandOverLooks()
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

// AdminHere decides which hosts get the admin app's pages: its own hosts, and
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
		State: d.state, Auth: setupAuth{d.service, d.login}, Settings: d.settings,
		Bundled: setupServer(d.bundled), BundledServer: d.bundled.MailServer(), RefreshBundled: d.refreshDomains,
		Discover: discoverServer(d.resolver), FindSieve: findSieve, Test: testServer(d.logger),
		Limiter: auth.NewLimiter(d.cfg.Limits().SignIn), SecureCookies: app.SecureCookies(),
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
		SecureCookies: app.SecureCookies(), TrustProxy: d.cfg.TrustedProxies(), Activity: d.activity,
	}
	mux.Handle(adminapi.HandoffBeginRoute, d.requireUser(adminapi.NewHandoffBeginHandler(handoff)))
	mux.Handle(adminapi.HandoffRedeemRoute, adminapi.NewHandoffRedeemHandler(handoff))
	var adminHosts, webmailHosts func(ctx context.Context, hosts []string) error
	var systemMailboxes *adminapi.BundledSystemMail
	if mox := d.bundled.Server(); mox != nil {
		adminHosts, webmailHosts = mox.SetAdminHosts, mox.SetWebmailHosts
		if b, ok := d.cfg.Bundled(); ok {
			systemMailboxes = &adminapi.BundledSystemMail{Server: mox, SMTP: b.SMTP}
		}
	}
	settingsHandler := d.requireUser(adminapi.NewSettingsAdminHandlers(adminapi.SettingsAdmin{
		Auth: d.service, Settings: d.settings, Activity: d.activity, Test: testServer(d.logger),
		AdminHosts: adminHosts, WebmailHosts: webmailHosts, Changed: systemMailChanged(d.bundled.ServerMail(), setupSteps(d.state, d.logger)), Keys: d.keys,
		Discover: discoverServer(d.resolver), LookupHost: lookupHost, PublicAddresses: d.publicAddresses.Get,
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

// setupAuth is the accounts as setup uses them, signing in at auth.
type setupAuth struct {
	auth.Service
	login func(context.Context, auth.LoginRequest) (auth.LoginResult, error)
}

func (a setupAuth) Login(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error) {
	return a.login(ctx, req)
}

// setupDeps is what mountSetup needs from the rest of the server.
type setupDeps struct {
	cfg     *config.Config
	state   *setup.Service
	service auth.Service
	// login signs the first administrator in, at auth.
	login    func(context.Context, auth.LoginRequest) (auth.LoginResult, error)
	settings *settings.Store
	bundled  *app.Bundled
	resolver *discovery.Resolver
	// RefreshDomains reads the bundled server's domains again, here and in the
	// other services.
	refreshDomains func(ctx context.Context) error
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
	// publicAddresses are the server's own, shown while the admin hosts are
	// set up.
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

// setupServer is the bundled server for setup's administrator step, nil
// without one.
func setupServer(b *app.Bundled) adminapi.SetupBundled {
	if b == nil {
		return nil
	}
	return b.Mox
}
