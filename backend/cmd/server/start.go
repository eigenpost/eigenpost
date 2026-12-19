package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/eigenpost/webmail/admin/server/setup"
	"github.com/eigenpost/webmail/core/server/access"
	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/brand"
	"github.com/eigenpost/webmail/core/server/changes"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/core/server/discovery"
	"github.com/eigenpost/webmail/core/server/identity"
	"github.com/eigenpost/webmail/core/server/imap/pool"
	"github.com/eigenpost/webmail/core/server/mailadmin"
	"github.com/eigenpost/webmail/core/server/provider"
	"github.com/eigenpost/webmail/core/server/settings"
	"github.com/eigenpost/webmail/core/server/sieve"
	"github.com/eigenpost/webmail/core/server/turnstile"
	"github.com/eigenpost/webmail/core/server/web"
	"github.com/eigenpost/webmail/webmail/server/datamove"
	"github.com/eigenpost/webmail/webmail/server/live"
	"github.com/eigenpost/webmail/webmail/server/push"
	"github.com/eigenpost/webmail/webmail/server/schedule"
	"github.com/eigenpost/webmail/webmail/server/webmailapi"
	"github.com/jackc/pgx/v5/pgxpool"
)

// server is what the halves share; one process runs both, or one of them. newServer fills it, mountSignIn,
// mountAdmin and mountWebmail add their routes and background work, and serve runs it.
type server struct {
	logger         *slog.Logger
	admin, webmail bool // the halves this process runs
	keys           keyrings
	operatorConfig *config.Config
	mux            *http.ServeMux

	// jobs is work that outlives its request, such as mailing a reset link; it stops with the server.
	jobs     context.Context
	stopJobs context.CancelFunc

	// Mail servers: how they are found, dialled and kept connected.
	bundled  *bundledServer
	resolver *discovery.Resolver
	dialFor  auth.DialPolicy
	imapPool *pool.Pool
	statuses *credentialStatuses
	closer   *connectionCloser

	// Who may sign in, and how Eigenpost looks and writes to them.
	rules            access.Evaluator
	operatorSettings *settings.Store
	humanCheckLive   *turnstile.Live
	pagePolicy       []web.Option
	brands           *brand.Store
	domainSenders    *domainSender
	systemMail       *systemMailer
	idTokens         *identity.Tokens

	// Everything from here on is nil without a database.
	dbPool           *pgxpool.Pool
	store            auth.Store
	authService      auth.Service
	tokens           *auth.TokenSigner
	accessCheck      api.AccessCheck
	sieveFinder      *auth.SieveFinder
	notices          *changes.Notices // carries the changes one service makes to the others on the same database
	setupState       *setup.Service   // the browser setup of a new install; nil without the admin half
	providerSet      *provider.Set
	providerSettings *provider.Store
	providerHandlers *api.ProviderHandlers
	grants           *provider.Tokens
	creds            mailCredentials

	// The webmail half's, set as it starts.
	hub                 *live.Hub
	pushManager         *push.Manager       // watches the mail of people with a push device; nil when push is off
	scheduler           *schedule.Scheduler // sends scheduled messages
	sievePool           *sieve.Pool         // keeps each account's ManageSieve connection between calls
	dataMove            *datamove.Job       // moves the data the webmail kept for the people on the bundled mox to it; nil without one
	correspondentsCache *webmailapi.CorrespondentsCache
	conversationIndexes *webmailapi.ConversationIndexes
}

// newServer reads the keys, the configuration and the database, and sets up what both halves use.
// Without a database it runs degraded: only the pages and /healthz.
func newServer(logger *slog.Logger, admin, webmail bool) *server {
	s := &server{logger: logger, admin: admin, webmail: webmail}

	// The keyset seals every stored secret. Without it nothing stored can be
	// read or written, so the server doesn't start. A new install makes its
	// own on the first start.
	keysetPath, err := ensureKeyset(s.logger)
	if err != nil {
		s.logger.Error("could not make the keyset (EIGENPOST_KEYSET_FILE, EIGENPOST_DATA_DIR)", "error", err)
		os.Exit(1)
	}
	if err := ensureAdminKeyset(s.logger); err != nil {
		s.logger.Error("could not make the admin's keyset", "error", err)
		os.Exit(1)
	}
	s.keys, err = loadKeyrings()
	if err != nil {
		s.logger.Error("could not load the keysets (EIGENPOST_KEYSET_FILE, and the admin's beside it)", "error", err)
		os.Exit(1)
	}

	// --- Operator configuration ---
	//
	// Read once, before anything else: an invalid file stops start-up.
	// operatorConfig is immutable; the resolver, the dial policy and the
	// access checks take it.
	s.operatorConfig, err = loadOperatorConfig(s.logger, os.Getenv("EIGENPOST_CONFIG"))
	if err != nil {
		s.logger.Error("invalid operator configuration (EIGENPOST_CONFIG)", "error", err)
		os.Exit(1)
	}
	s.logger.Info("operator configuration loaded", "path", os.Getenv("EIGENPOST_CONFIG"))
	if err := humanCheck(s.operatorConfig, os.Getenv); err != nil {
		s.logger.Error("invalid human check", "error", err)
		os.Exit(1)
	}

	// One resolver (configuration, then discovery, cached per domain) for
	// every sign-in, and one dial policy for every mail-server connection:
	// hosts the configuration doesn't name go through the guarded dialer.
	// The bundled mail server's domains are routed to it ahead of `default` and
	// discovery, from a list read now and every few minutes after.
	s.bundled, err = newBundled(s.operatorConfig)
	if err != nil {
		s.logger.Error("could not set up the bundled mail server", "error", err)
		os.Exit(1)
	}
	if err := s.bundled.limitWebmail(); err != nil {
		s.logger.Error("could not set up the bundled mail server", "error", err)
		os.Exit(1)
	}
	s.resolver = discovery.New(s.operatorConfig, append([]discovery.Option{discovery.WithLogger(s.logger)}, s.bundled.resolverOptions()...)...)
	s.bundled.firstRefresh(s.resolver, s.logger)
	s.dialFor = dialPolicy(s.operatorConfig, discovery.NewSafeDialer(nil).DialContext)
	// Who may sign in and be added: the stored access rules, or before the
	// database is up those read from the operator file's older lists.
	s.rules = accessRules(s.operatorConfig, s.resolver, provider.NewMXCache(net.DefaultResolver))

	// Set once the database is up, before the server starts. Without a database the
	// server runs degraded on purpose, so only a database it has can fail this.
	var healthDB *pgxpool.Pool

	s.mux = http.NewServeMux()
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if healthDB != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := healthDB.Ping(ctx); err != nil {
				s.logger.Warn("healthz: database not answering", "error", err)
				http.Error(w, "database not answering", http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("ok")); err != nil {
			s.logger.Debug("healthz: write response", "error", err)
		}
	})

	// --- Account Management wiring ---
	//
	// Every IMAP/SMTP/Sieve route below is backed by a per-authenticated-
	// person, per-account resolver over the auth store; IMAP connections come
	// from the connection pool.
	//
	// Failure to set up the database/encryption prerequisites degrades
	// gracefully: a warning is logged, and only the auth-dependent routes are
	// left unmounted -- /healthz keeps working either way.
	// --- Persistent IMAP connections ---
	//
	// resolveIMAPEngine below lends a logged-in session per request instead
	// of connecting and logging in every time, and the auth service closes
	// an account's sessions when its credentials change, it is removed, or
	// its user logs out.
	poolCfg, err := pool.ConfigFromEnv()
	if err != nil {
		s.logger.Warn("invalid IMAP pool settings; using the defaults", "error", err)
		poolCfg = pool.DefaultConfig()
	}
	// Settings older versions read: still set, they change nothing.
	for _, name := range []string{"EIGENPOST_IMAP_POOL", "EIGENPOST_IMAP_POOL_MAX", "EIGENPOST_IMAP_POOL_IDLE", "EIGENPOST_LIVE_POLL_INTERVAL", "EIGENPOST_LIVE_RECOVERY_WINDOW"} {
		if _, set := os.LookupEnv(name); set {
			s.logger.Warn("ignoring a setting this version no longer reads", "name", name)
		}
	}

	// Work that outlives its request, such as mailing a reset link, stops with the server.
	s.jobs, s.stopJobs = context.WithCancel(context.Background())
	go s.resolver.KeepBundledFresh(s.jobs)
	authOpts := []auth.ServiceOption{
		auth.WithServerResolver(s.resolver), auth.WithDialPolicy(s.dialFor), auth.WithAccess(s.rules),
		// Failed sign-ins and wrong two-factor codes are slowed per address
		// and per client IP; a limit with attempts 0 is off
		// and was warned about when the configuration loaded.
		auth.WithLimits(s.operatorConfig.Limits()),
		auth.WithBackground(s.jobs),
	}
	// The brands given to hosts, domains and people, kept in the database
	// and read again on each change; none until the database is up.
	s.brands = brand.NewStore(s.operatorConfig)
	// The admin app's settings over the file's: the file's alone until the
	// database is up, then put in force through operatorConfig, which every
	// part of the server reads.
	s.operatorSettings = settings.NewStore(s.operatorConfig, s.keys.webmail, s.keys.admin)
	// The human check for sign-in and the forgotten-password form, as the
	// admin app or the file sets it, read on each use.
	s.humanCheckLive = turnstile.NewLive(s.operatorSettings.HumanCheck)
	s.pagePolicy = []web.Option{web.WithHumanCheck(s.humanCheckLive.On)}
	s.domainSenders = s.bundled.domainSender()
	s.systemMail = newSystemMailer(s.operatorConfig, s.dialFor, s.logger, s.brands.BrandForPerson, s.operatorSettings, s.domainSenders)
	authOpts = append(authOpts, accountAccessOptions(s.operatorConfig, s.logger, s.brands.BrandForPerson, s.systemMail)...)
	authOpts = append(authOpts, s.bundled.authOptions(s.resolver)...)
	// With the bundled server's identity service, its mailboxes sign in with
	// tokens and keep no password; idStore gets the database below.
	var idStore *identityStore
	s.idTokens, idStore, err = s.bundled.identityTokens(s.logger, s.keys.webmail.Keyring)
	if err != nil {
		s.logger.Error("could not set up the bundled mail server's identity service", "error", err)
		os.Exit(1)
	}
	// With it, the bundled server makes and sends Eigenpost's own mail, in
	// the looks and languages handed to it.
	s.bundled.useServerMail(s.operatorConfig, s.brands.Given, s.logger)
	s.systemMail.server = s.bundled.serverMail()
	s.brands.OnChange(s.bundled.serverMail().handOverLooks)

	if s.idTokens != nil {
		authOpts = append(authOpts, auth.WithIdentity(s.idTokens), auth.WithSecondFactorRequired(s.bundled.secondFactorRequired()),
			// A person skipped for tokens that couldn't be renewed is moved
			// with the ones their sign-in just gave.
			auth.WithSignedIn(func(userID string) {
				if s.dataMove != nil {
					s.dataMove.SignedIn(userID)
				}
			}))
	}
	// The bootstrap address becomes an administrator as it signs in, so a
	// fresh install needs no restart; it is also promoted at start below.
	if address, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
		authOpts = append(authOpts, auth.WithBootstrapAdmin(address))
	}
	// closer ends live watches, then the pool's sessions, on logout,
	// account removal and credential updates; its hub is set below once
	// the hub exists, before the server starts.
	s.closer = &connectionCloser{}
	// statuses keeps each account's credential status in step with the
	// logins made with its stored password, and stops those logins while
	// the server refuses it. Its store is set once setupAuth succeeds,
	// before the server starts; the pool's login hook only runs during
	// requests.
	s.statuses = newCredentialStatuses(s.logger)
	if s.idTokens != nil {
		s.statuses.setup = s.idTokens.SetupRequired
	}
	poolCfg.Logger = s.logger
	// Every login the pool performs -- for a request, a watch, a probe,
	// a reconnect or a replacement -- goes through statuses.
	poolCfg.StartLogin = s.statuses.start
	s.imapPool = pool.New(poolCfg)
	s.closer.pool = s.imapPool
	s.closer.statuses = s.statuses
	authOpts = append(authOpts, auth.WithConnectionCloser(s.closer))
	s.logger.Info("imap connection pool on", "perAccount", poolCfg.PerAccount, "maxTotal", poolCfg.MaxTotal, "idleTimeout", poolCfg.IdleTimeout.String())

	// sieveFinder fills in missing Sieve settings at sign-in, add-account
	// and an account's first Sieve request.
	var ok bool
	s.dbPool, s.authService, s.store, s.tokens, s.sieveFinder, ok = setupAuth(s.logger, s.keys.webmail.Keyring, s.resolver, authOpts...)
	healthDB = s.dbPool
	if ok {
		s.domainSenders.useChecks(&mailadmin.PostgresChecks{Pool: s.dbPool})
	}

	if !ok {
		return s
	}
	s.notices = changes.New(s.dbPool, s.logger)
	s.closer.notices = s.notices
	s.notices.On(changes.User, s.closer.closeUser)
	s.notices.On(changes.Domains, func(ctx context.Context, _ string) error { return s.resolver.Refresh(ctx) })
	s.notices.On(changes.Settings, func(ctx context.Context, _ string) error { return s.operatorSettings.Reload(ctx) })
	s.notices.On(changes.Brands, func(ctx context.Context, _ string) error { return s.brands.Reload(ctx) })
	if err := moveAdminSecrets(context.Background(), s.dbPool, s.keys, s.logger); err != nil {
		s.logger.Error("could not seal the admin's secrets with the admin's keyset", "error", err)
		os.Exit(1)
	}
	if err := s.operatorSettings.Open(context.Background(), &settings.PostgresRows{Pool: s.dbPool}); err != nil {
		s.logger.Error("could not read the admin app's settings; the operator file's are used", "error", err)
	}
	// Setup is the admin app's, with its one code.
	if s.admin {
		var setupOpts []setup.Option
		if _, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
			setupOpts = append(setupOpts, setup.WithBootstrapAdmin())
		}
		setupCtx, setupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		s.setupState, err = setup.Start(setupCtx, &setup.PostgresStore{Pool: s.dbPool}, dataDir(keysetPath), s.logger, setupOpts...)
		setupCancel()
		if err != nil {
			s.logger.Error("could not read the setup's state", "error", err)
			os.Exit(1)
		}
	}

	// dbPool is closed explicitly at the end of main, after the HTTP
	// server and the IMAP pool: a defer would be skipped by os.Exit.
	s.statuses.store, s.statuses.keyring = s.store, s.keys.webmail.Keyring
	if idStore != nil {
		if err := idStore.useDatabase(s.store, s.dbPool); err != nil {
			s.logger.Error("could not set up the bundled mail server's identity service", "error", err)
			os.Exit(1)
		}
	}
	s.bundled.serverMail().useDatabase(s.dbPool)
	// Brands live in the admin app; the operator file's are copied in once.
	if err := s.brands.Open(context.Background(), &brand.PostgresRows{Pool: s.dbPool}); err != nil {
		s.logger.Error("could not read the brands; none is shown until a restart reads them", "error", err)
	} else if err := s.brands.CopyFileBrands(context.Background(), s.logger); err != nil {
		s.logger.Error("could not copy the operator file's brands into the admin app", "error", err)
	}

	// Accounts at Google and Microsoft sign in with access tokens renewed
	// from their stored grant. The set is the operator file's
	// registrations with the dashboard's over them, swapped when an
	// administrator changes one.
	providers, err := buildProviders(s.operatorConfig)
	if err != nil {
		s.logger.Error("could not set up sign-in through the providers (providers in EIGENPOST_CONFIG)", "error", err)
		os.Exit(1)
	}
	s.providerSet = provider.NewSet(providers)
	s.providerSettings = provider.NewStore(s.operatorConfig, s.keys.webmail.Keyring, s.providerSet)
	if err := s.providerSettings.Open(context.Background(), &provider.PostgresSettings{Pool: s.dbPool}); err != nil {
		s.logger.Error("could not read the dashboard's sign-in providers; the operator file's are used", "error", err)
	}
	s.notices.On(changes.Providers, func(ctx context.Context, _ string) error { return s.providerSettings.Reload(ctx) })
	s.grants = providerTokens(s.logger, s.providerSet, s.store, s.keys.webmail.Keyring)
	s.closer.grants = s.grants
	s.closer.identity = s.idTokens
	s.creds = mailCredentials{keyring: s.keys.webmail.Keyring, tokens: s.grants, identity: s.idTokens, bundledIMAPHost: s.bundled.imapHost()}

	return s
}
