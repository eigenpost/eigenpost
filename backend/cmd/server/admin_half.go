package main

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/eigenpost/webmail/admin/server/activity"
	"github.com/eigenpost/webmail/admin/server/adminapi"
	"github.com/eigenpost/webmail/admin/server/dnscert"
	"github.com/eigenpost/webmail/admin/server/publicaddr"
	"github.com/eigenpost/webmail/admin/server/recovery"
	"github.com/eigenpost/webmail/admin/server/release"
	"github.com/eigenpost/webmail/admin/server/setup"
	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/core/server/mailadmin"
	"github.com/eigenpost/webmail/core/server/secrets"
	buildversion "github.com/eigenpost/webmail/core/server/version"
)

// mountAdmin serves the admin app's routes and runs its background work: DNS, certificates, the
// version check, the daily pruning and what every mailbox and domain on the bundled server keeps to.
func (s *server) mountAdmin(setupState *setup.Service) {
	s.adminHere, s.setupNeeded = adminHere(s.operatorConfig, setupState), setupState.Needed
	// Delivery history shows only what the bundled server keeps, which is
	// nothing for a mailbox until this sets it.
	go s.bundled.keepHistory(s.jobs, s.logger)
	go s.bundled.relaxDKIM(s.jobs, s.logger)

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
	activityLog := activity.NewLog(s.dbPool)
	// The server's public addresses, for the records the admin hosts
	// need; found at first ask and kept a while.
	publicAddresses := publicaddr.New(listening(s.bundled), s.logger)
	// The records published through the DNS provider in force, if any.
	dns := dnsPublisher(s.operatorConfig, s.operatorSettings, s.bundled.server(), publicAddresses.Get)
	// DKIM keys that stopped signing go a week later, with the daily prune.
	dkimKeys := &mailadmin.PostgresDKIM{Pool: s.dbPool}
	var dkimRetirement dkimRemover
	// Certificates proved through DNS, renewed with the daily prune.
	var certs *dnscert.Manager
	var certRenewal certRenewer
	if server := s.bundled.server(); server != nil {
		dkimRetirement = adminapi.DKIMRetirement{Server: server, Store: dkimKeys, DNS: dns}
		b, _ := s.operatorConfig.Bundled()
		certs = &dnscert.Manager{
			Directory: b.ACMEDirectory, Accounts: &dnscert.PostgresAccounts{Pool: s.dbPool}, Keys: s.keys.admin,
			Connect: dns.Connect, Server: server, Background: s.jobs,
		}
		certRenewal = certs
	}
	go pruneDaily(s.jobs, activityLog, s.store, dkimRetirement, certRenewal, s.logger)
	adminHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewAdminHandlers(s.authService, recovery.NewLog(s.dbPool), activityLog))
	s.mux.Handle("POST /api/v1/admin/users/{userID}/2fa/disable", adminHandler)
	s.mux.Handle("GET /api/v1/admin/recovery-actions", adminHandler)
	// The dashboard's domains, mailboxes and aliases on the bundled mail
	// server. The handlers check the administrator role on every call; an
	// access token exists only once two-factor is done.
	// DNS checks run in the background and stop with the server; the
	// last of each domain is kept, so a restart shows it at once.
	// A newer Eigenpost release, asked of GitHub daily while the administrators keep the check on: shown
	// on the overview and mailed to them once.
	versionCheck := &release.Checker{
		Running: buildversion.Release(), On: s.operatorSettings.VersionCheck, Logger: s.logger,
		Mail: func(ctx context.Context, rel release.Release) error {
			return s.authService.MailNewVersion(ctx, rel.Version, rel.URL)
		},
		Mailed: &release.PostgresMailed{Pool: s.dbPool},
	}
	go versionCheck.Run(s.jobs)
	mailAdminHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewMailAdminHandlers(adminapi.MailAdmin{
		Auth: s.authService, Server: s.bundled.server(), Refresh: refreshDomains(s.resolver, s.notices), Activity: activityLog, Background: s.jobs,
		RoutedElsewhere: routedElsewhere(s.operatorConfig), Checks: &mailadmin.PostgresChecks{Pool: s.dbPool}, SignInAt: s.operatorConfig.SignInAt,
		Webmail: s.operatorConfig.WebmailOf, SignInOnlyThere: s.operatorConfig.SignInOnlyThere, Settings: s.operatorSettings,
		DKIMKeys: dkimKeys, SenderProblem: s.domainSenders.problem, DNS: dns, Certificates: certs,
		DNSProvider: func() string { return s.operatorConfig.DNS().Provider },
		NewVersion: func() (string, string, bool) {
			rel, ok := versionCheck.Available()
			return rel.Version, rel.URL, ok
		},
	}))
	for _, pattern := range adminapi.MailAdminRoutes() {
		s.mux.Handle(pattern, mailAdminHandler)
	}
	// Moving another server's mailboxes into the bundled one, in the
	// background until the server stops.
	importHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewImportAdminHandlers(adminapi.ImportAdmin{
		Auth: s.authService, Runner: optionalRunner(importRunner(s.jobs, newImporter(s.bundled, s.dbPool, s.keys, s.logger, importSourceDial(s.dialFor)))), Activity: activityLog,
	}))
	for _, pattern := range adminapi.ImportAdminRoutes {
		s.mux.Handle(pattern, importHandler)
	}
	// Administrators, the activity log and the admin app's own settings,
	// which need no mail server.
	peopleAdminHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewPeopleAdminHandlers(adminapi.PeopleAdmin{
		Auth: s.authService, Activity: activityLog, Webmail: s.operatorConfig.Webmail, Server: s.bundled.server(),
		PublicAddresses: publicAddresses.Get,
	}))
	for _, pattern := range adminapi.PeopleAdminRoutes {
		s.mux.Handle(pattern, peopleAdminHandler)
	}
	// Brands and sign-in providers in the dashboard, for administrators.
	brandAdminHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewBrandAdminHandlers(adminapi.BrandAdmin{
		Auth: s.authService, Brands: s.brands, Activity: activityLog,
	}))
	for _, pattern := range adminapi.BrandAdminRoutes {
		s.mux.Handle(pattern, brandAdminHandler)
	}
	// The brand editor's mail preview, made as the install makes mail.
	brandMailHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewBrandMailHandlers(adminapi.BrandMail{
		Auth: s.authService, Brands: s.brands, Mailer: brandMail{server: s.bundled.serverMail(), mailer: s.systemMail, cfg: s.operatorConfig},
	}))
	for _, pattern := range adminapi.BrandMailRoutes {
		s.mux.Handle(pattern, brandMailHandler)
	}
	providerAdminHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewProviderAdminHandlers(adminapi.ProviderAdmin{
		Auth: s.authService, Providers: s.providerSettings, Webmails: s.operatorConfig.WebmailAddresses, Activity: activityLog,
	}))
	for _, pattern := range adminapi.ProviderAdminRoutes {
		s.mux.Handle(pattern, providerAdminHandler)
	}
	// Setup, the settings the operator file holds, and the keys.
	keysAdmin := &keyManager{keys: s.keys, pool: s.dbPool, logger: s.logger, jobs: s.jobs}
	recordCtx, recordCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := keysAdmin.record(recordCtx); err != nil {
		s.logger.Warn("could not note the keys' dates", "error", err)
	}
	recordCancel()
	mountSetup(s.mux, setupDeps{
		cfg: s.operatorConfig, state: setupState, service: s.authService, settings: s.operatorSettings, bundled: s.bundled,
		resolver: s.resolver, refreshDomains: refreshDomains(s.resolver, s.notices), access: s.rules, activity: activityLog, keys: keysAdmin, logger: s.logger, publicAddresses: publicAddresses,
		dialFor: s.dialFor, brandFor: s.brands.BrandForPerson, dns: dns,
		requireUser: func(h http.Handler) http.Handler { return api.RequireAccessToken(s.tokens, s.accessCheck)(h) },
	})
	invitationsHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(adminapi.NewInvitationHandlers(s.authService, invitationDomains(s.operatorConfig, s.resolver), activityLog))
	s.mux.Handle("GET /api/v1/admin/invitations", invitationsHandler)
	s.mux.Handle("POST /api/v1/admin/invitations", invitationsHandler)
	s.mux.Handle("POST /api/v1/admin/invitations/{id}/resend", invitationsHandler)
	s.mux.Handle("DELETE /api/v1/admin/invitations/{id}", invitationsHandler)

}

// openAdmin does what must come before anything stored is read: the admin's secrets go under the
// admin's keyset, and the setup of a new install starts, with its one code.
func openAdmin(s *server) *setup.Service {
	if err := moveAdminSecrets(context.Background(), s.dbPool, s.keys, s.logger); err != nil {
		s.logger.Error("could not seal the admin's secrets with the admin's keyset", "error", err)
		os.Exit(1)
	}
	var opts []setup.Option
	if _, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
		opts = append(opts, setup.WithBootstrapAdmin())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	state, err := setup.Start(ctx, &setup.PostgresStore{Pool: s.dbPool}, dataDir(secrets.Path()), s.logger, opts...)
	if err != nil {
		s.logger.Error("could not read the setup's state", "error", err)
		os.Exit(1)
	}
	return state
}
