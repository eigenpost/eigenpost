package adminapp

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/activity"
	"github.com/eigenpost/eigenpost/admin/server/adminapi"
	"github.com/eigenpost/eigenpost/admin/server/dnscert"
	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/admin/server/recovery"
	"github.com/eigenpost/eigenpost/admin/server/release"
	"github.com/eigenpost/eigenpost/admin/server/setup"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/secrets"

	buildversion "github.com/eigenpost/eigenpost/core/server/version"
)

// Mount serves the admin app's routes and runs its background work: DNS, certificates, the
// version check, the daily pruning and what every mailbox and domain on the bundled server keeps to.
func Mount(s *app.Server, setupState *setup.Service, login func(context.Context, auth.LoginRequest) (auth.LoginResult, error)) {
	// --- First-administrator bootstrap ---
	//
	// IsAdministrator is deliberately not self-service: an operator-set
	// env var promotes one already-existing User to administrator as the
	// admin starts. Best-effort and non-fatal, matching this function's
	// existing degrade-gracefully convention -- a failure here must
	// never prevent the server from starting.
	if bootstrapAdmin := os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL"); bootstrapAdmin != "" {
		if address, err := config.NormalizeAddress(bootstrapAdmin); err != nil {
			s.Logger.Warn("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL is not an email address")
		} else {
			bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 10*time.Second)
			promoted, err := s.Store.PromoteAdministratorByAddress(bootstrapCtx, address)
			bootstrapCancel()
			if err != nil {
				s.Logger.Warn("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: failed to promote administrator", "error", err)
			} else if !promoted {
				s.Logger.Info("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: nobody has signed in with that address yet; it becomes an administrator when it does")
			} else {
				s.Logger.Info("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: promoted matching User to administrator")
			}
		}
	}

	s.AdminHere, s.SetupNeeded = adminHere(s.OperatorConfig, setupState), setupState.Needed
	// Delivery history shows only what the bundled server keeps, which is
	// nothing for a mailbox until this sets it.
	go s.Bundled.KeepHistory(s.Jobs, s.Logger)
	go s.Bundled.RelaxDKIM(s.Jobs, s.Logger)

	// --- Administrator recovery wiring ---
	//
	// Both admin endpoints need only RequireAccessToken, same reasoning
	// as the account-management routes above: auth.Service's
	// AdminDisableTwoFactor/RequireAdministrator re-verify the
	// caller's administrator role (ErrNotAdministrator) rather than trusting anything derived here,
	// so no separate "require administrator" middleware exists --
	// admin_handlers.go's own error mapping is the only enforcement
	// point needed at this layer.
	// What administrators change in the admin app, kept 90 days; the
	// people's sign-ins, kept 30.
	activityLog := activity.NewLog(s.DBPool)
	// The server's public addresses, for the records the admin hosts
	// need; found at first ask and kept a while.
	publicAddresses := publicaddr.New(listening(s.Bundled), s.Logger)
	// The records published through the DNS provider in force, if any.
	dns := dnsPublisher(s.OperatorConfig, s.OperatorSettings, s.Bundled.Server(), publicAddresses.Get)
	// DKIM keys that stopped signing go a week later, with the daily prune.
	dkimKeys := &mailadmin.PostgresDKIM{Pool: s.DBPool}
	var dkimRetirement dkimRemover
	// Certificates proved through DNS, renewed with the daily prune.
	var certs *dnscert.Manager
	var certRenewal certRenewer
	if server := s.Bundled.Server(); server != nil {
		dkimRetirement = adminapi.DKIMRetirement{Server: server, Store: dkimKeys, DNS: dns}
		b, _ := s.OperatorConfig.Bundled()
		certs = &dnscert.Manager{
			Directory: b.ACMEDirectory, Accounts: &dnscert.PostgresAccounts{Pool: s.DBPool}, Keys: s.Keys.Admin,
			Connect: dns.Connect, Server: server, Background: s.Jobs,
		}
		certRenewal = certs
	}
	go pruneDaily(s.Jobs, activityLog, s.Store, dkimRetirement, certRenewal, s.Logger)
	adminHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewAdminHandlers(s.AuthService, recovery.NewLog(s.DBPool), activityLog))
	s.Mux.Handle("POST /api/v1/admin/users/{userID}/2fa/disable", adminHandler)
	s.Mux.Handle("GET /api/v1/admin/recovery-actions", adminHandler)
	// The dashboard's domains, mailboxes and aliases on the bundled mail
	// server. The handlers check the administrator role on every call; an
	// access token exists only once two-factor is done.
	// DNS checks run in the background and stop with the server; the
	// last of each domain is kept, so a restart shows it at once.
	// A newer Eigenpost release, asked of GitHub daily while the administrators keep the check on: shown
	// on the overview and mailed to them once.
	versionCheck := &release.Checker{
		Running: buildversion.Release(), On: s.OperatorSettings.VersionCheck, Logger: s.Logger,
		Mail: func(ctx context.Context, rel release.Release) error {
			return s.AuthService.MailNewVersion(ctx, rel.Version, rel.URL)
		},
		Mailed: &release.PostgresMailed{Pool: s.DBPool},
	}
	go versionCheck.Run(s.Jobs)
	mailAdminHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewMailAdminHandlers(adminapi.MailAdmin{
		Auth: s.AuthService, Server: s.Bundled.Server(), Refresh: app.RefreshDomains(s.Resolver, s.Notices), Activity: activityLog, Background: s.Jobs,
		RoutedElsewhere: app.RoutedElsewhere(s.OperatorConfig), Checks: &mailadmin.PostgresChecks{Pool: s.DBPool}, SignInAt: s.OperatorConfig.SignInAt,
		Webmail: s.OperatorConfig.WebmailOf, SignInOnlyThere: s.OperatorConfig.SignInOnlyThere, Settings: s.OperatorSettings,
		DKIMKeys: dkimKeys, SenderProblem: s.DomainSenders.Problem, DNS: dns, Certificates: certs,
		DNSProvider: func() string { return s.OperatorConfig.DNS().Provider },
		NewVersion: func() (string, string, bool) {
			rel, ok := versionCheck.Available()
			return rel.Version, rel.URL, ok
		},
	}))
	for _, pattern := range adminapi.MailAdminRoutes() {
		s.Mux.Handle(pattern, mailAdminHandler)
	}
	// Moving another server's mailboxes into the bundled one, in the
	// background until the server stops.
	importHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewImportAdminHandlers(adminapi.ImportAdmin{
		Auth: s.AuthService, Runner: optionalRunner(importRunner(s.Jobs, newImporter(s.Bundled, s.DBPool, s.Keys, s.Logger, importSourceDial(s.DialFor)))), Activity: activityLog,
	}))
	for _, pattern := range adminapi.ImportAdminRoutes {
		s.Mux.Handle(pattern, importHandler)
	}
	// Administrators, the activity log and the admin app's own settings,
	// which need no mail server.
	peopleAdminHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewPeopleAdminHandlers(adminapi.PeopleAdmin{
		Auth: s.AuthService, Activity: activityLog, Webmail: s.OperatorConfig.Webmail, Server: s.Bundled.Server(),
		PublicAddresses: publicAddresses.Get,
	}))
	for _, pattern := range adminapi.PeopleAdminRoutes {
		s.Mux.Handle(pattern, peopleAdminHandler)
	}
	// Brands and sign-in providers in the dashboard, for administrators.
	brandAdminHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewBrandAdminHandlers(adminapi.BrandAdmin{
		Auth: s.AuthService, Brands: s.Brands, Activity: activityLog,
	}))
	for _, pattern := range adminapi.BrandAdminRoutes {
		s.Mux.Handle(pattern, brandAdminHandler)
	}
	// The brand editor's mail preview, made as the install makes mail.
	brandMailHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewBrandMailHandlers(adminapi.BrandMail{
		Auth: s.AuthService, Brands: s.Brands, Mailer: brandMail{server: s.Bundled.ServerMail(), mailer: s.SystemMail, cfg: s.OperatorConfig},
	}))
	for _, pattern := range adminapi.BrandMailRoutes {
		s.Mux.Handle(pattern, brandMailHandler)
	}
	providerAdminHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewProviderAdminHandlers(adminapi.ProviderAdmin{
		Auth: s.AuthService, Providers: s.ProviderSettings, Webmails: s.OperatorConfig.WebmailAddresses, Activity: activityLog,
	}))
	for _, pattern := range adminapi.ProviderAdminRoutes {
		s.Mux.Handle(pattern, providerAdminHandler)
	}
	// Setup, the settings the operator file holds, and the keys.
	keysAdmin := &keyManager{keys: s.Keys, pool: s.DBPool, logger: s.Logger, jobs: s.Jobs}
	recordCtx, recordCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := keysAdmin.record(recordCtx); err != nil {
		s.Logger.Warn("could not note the keys' dates", "error", err)
	}
	recordCancel()
	mountSetup(s.Mux, setupDeps{
		cfg: s.OperatorConfig, state: setupState, service: s.AuthService, login: login, settings: s.OperatorSettings, bundled: s.Bundled,
		resolver: s.Resolver, refreshDomains: app.RefreshDomains(s.Resolver, s.Notices), access: s.Rules, activity: activityLog, keys: keysAdmin, logger: s.Logger, publicAddresses: publicAddresses,
		dialFor: s.DialFor, brandFor: s.Brands.BrandForPerson, dns: dns,
		requireUser: func(h http.Handler) http.Handler { return api.RequireAccessToken(s.Tokens, s.AccessCheck)(h) },
	})
	invitationsHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(adminapi.NewInvitationHandlers(s.AuthService, app.InvitationDomains(s.OperatorConfig, s.Resolver), activityLog))
	s.Mux.Handle("GET /api/v1/admin/invitations", invitationsHandler)
	s.Mux.Handle("POST /api/v1/admin/invitations", invitationsHandler)
	s.Mux.Handle("POST /api/v1/admin/invitations/{id}/resend", invitationsHandler)
	s.Mux.Handle("DELETE /api/v1/admin/invitations/{id}", invitationsHandler)

}

// Open does what must come before anything stored is read: the admin's secrets go under the
// admin's keyset, and the setup of a new install starts, with its one code.
func Open(s *app.Server) *setup.Service {
	if err := moveAdminSecrets(context.Background(), s.DBPool, s.Keys, s.Logger); err != nil {
		s.Logger.Error("could not seal the admin's secrets with the admin's keyset", "error", err)
		os.Exit(1)
	}
	var opts []setup.Option
	if _, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
		opts = append(opts, setup.WithBootstrapAdmin())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, err := setup.Start(ctx, &setup.PostgresStore{Pool: s.DBPool}, app.DataDir(secrets.Path()), s.Logger, opts...)
	if err != nil {
		s.Logger.Error("could not read the setup's state", "error", err)
		os.Exit(1)
	}
	return state
}
