package app

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/eigenpost/eigenpost/core/server/access"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/brand"
	"github.com/eigenpost/eigenpost/core/server/changes"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/identity"
	"github.com/eigenpost/eigenpost/core/server/imap/pool"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/core/server/sieve"
	"github.com/eigenpost/eigenpost/core/server/turnstile"
	"github.com/eigenpost/eigenpost/core/server/web"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Server is what the services share; a process runs one of them. New fills it, the service's own
// package mounts its routes and background work, and Serve runs it.
type Server struct {
	Logger *slog.Logger
	Service
	Keys           Keyrings
	OperatorConfig *config.Config
	Mux            *http.ServeMux

	// jobs is work that outlives its request, such as mailing a reset link; it stops with the server.
	Jobs     context.Context
	stopJobs context.CancelFunc

	// Mail servers: how they are found, dialled and kept connected.
	Bundled  *Bundled
	Resolver *discovery.Resolver
	DialFor  auth.DialPolicy
	IMAPPool *pool.Pool
	Statuses *credentialStatuses
	Closer   *ConnectionCloser

	// Who may sign in, and how Eigenpost looks and writes to them.
	Rules            access.Evaluator
	OperatorSettings *settings.Store
	HumanCheck       *turnstile.Live
	pagePolicy       []web.Option
	Brands           *brand.Store
	DomainSenders    *domainSender
	SystemMail       *systemMailer
	IdTokens         *identity.Tokens

	// Everything from here on is nil without a database.
	DBPool           *pgxpool.Pool
	Store            auth.Store
	AuthService      auth.Service
	Tokens           *auth.TokenSigner
	AccessCheck      api.AccessCheck
	SieveFinder      *auth.SieveFinder
	Notices          *changes.Notices // carries the changes one service makes to the others on the same database
	ProviderSet      *provider.Set
	ProviderSettings *provider.Store
	Grants           *provider.Tokens
	Creds            MailCredentials

	// What the service adds as it starts. Each may be nil.
	SignedIn       func(userID string)       // after a sign-in on the bundled mox
	ChoicesChanged func(userID string)       // a person's preferences or accounts changed, here or elsewhere
	AccountChanged func(accountID string)    // an account's sign-in changed or it is gone, here or elsewhere
	AdminHere      func(host string) bool    // which hosts get the admin app's pages
	Finished       <-chan struct{}           // closed when the service's work is done and it should stop, as setup's is
	StopSending    func(ctx context.Context) // ends the sends in flight, as the server stops
	EndStreams     func()                    // ends what never finishes by itself, as the server stops
	SievePool      *sieve.Pool               // keeps each account's ManageSieve connection between calls
}

// New reads the keys, the configuration and the database, and sets up what every service uses.
// Without a database it runs degraded: only the pages and /healthz.
// afterDatabase runs once the database is open, before anything stored is read.
func New(logger *slog.Logger, service Service, afterDatabase func(*Server)) *Server {
	s := &Server{Logger: logger, Service: service}

	// The keysets seal every stored secret. Without them nothing stored can be
	// read or written, so the server doesn't start. A new install makes its
	// own on the first start.
	var err error
	s.Keys, err = loadOwnKeyrings(s.Logger, service)
	if err != nil {
		s.Logger.Error("could not load the keysets (EIGENPOST_KEYSET_FILE, and the admin's beside it)", "error", err)
		os.Exit(1)
	}

	// --- Operator configuration ---
	//
	// Read once, before anything else: an invalid file stops start-up.
	// OperatorConfig is immutable; the resolver, the dial policy and the
	// access checks take it.
	s.OperatorConfig, err = loadOwnConfig(s.Logger, os.Getenv("EIGENPOST_CONFIG"), service == Admin)
	if err != nil {
		s.Logger.Error("invalid operator configuration (EIGENPOST_CONFIG)", "error", err)
		os.Exit(1)
	}
	s.AdminHere = s.OperatorConfig.IsAdminHost
	s.Logger.Info("operator configuration loaded", "path", os.Getenv("EIGENPOST_CONFIG"))
	if err := humanCheck(s.OperatorConfig, os.Getenv); err != nil {
		s.Logger.Error("invalid human check", "error", err)
		os.Exit(1)
	}

	// One resolver (configuration, then discovery, cached per domain) for
	// every sign-in, and one dial policy for every mail-server connection:
	// hosts the configuration doesn't name go through the guarded dialer.
	// The bundled mail server's domains are routed to it ahead of `default` and
	// discovery, from a list read once the database is up and every few minutes after.
	s.Bundled, err = NewBundled(s.OperatorConfig)
	if err != nil {
		s.Logger.Error("could not set up the bundled mail server", "error", err)
		os.Exit(1)
	}
	if err := s.Bundled.UseKeys(service, s.Keys.Webmail.Keyring); err != nil {
		s.Logger.Error("could not set up the bundled mail server", "error", err)
		os.Exit(1)
	}
	s.Resolver = discovery.New(s.OperatorConfig, append([]discovery.Option{discovery.WithLogger(s.Logger)}, s.Bundled.ResolverOptions()...)...)
	s.DialFor = DialPolicy(s.OperatorConfig, discovery.NewSafeDialer(nil).DialContext)
	// Who may sign in and be added: the stored access rules, or before the
	// database is up those read from the operator file's older lists.
	s.Rules = accessRules(s.OperatorConfig, s.Resolver, provider.NewMXCache(net.DefaultResolver))

	// Set once the database is up, before the server starts. Without a database the
	// server runs degraded on purpose, so only a database it has can fail this.
	var healthDB *pgxpool.Pool

	s.Mux = http.NewServeMux()
	s.Mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if healthDB != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := healthDB.Ping(ctx); err != nil {
				s.Logger.Warn("healthz: database not answering", "error", err)
				http.Error(w, "database not answering", http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusOK)
		if _, err := w.Write([]byte("ok")); err != nil {
			s.Logger.Debug("healthz: write response", "error", err)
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
		s.Logger.Warn("invalid IMAP pool settings; using the defaults", "error", err)
		poolCfg = pool.DefaultConfig()
	}
	// Settings older versions read: still set, they change nothing.
	for _, name := range []string{"EIGENPOST_IMAP_POOL", "EIGENPOST_IMAP_POOL_MAX", "EIGENPOST_IMAP_POOL_IDLE", "EIGENPOST_LIVE_POLL_INTERVAL", "EIGENPOST_LIVE_RECOVERY_WINDOW"} {
		if _, set := os.LookupEnv(name); set {
			s.Logger.Warn("ignoring a setting this version no longer reads", "name", name)
		}
	}

	// Work that outlives its request, such as mailing a reset link, stops with the server.
	s.Jobs, s.stopJobs = context.WithCancel(context.Background())
	authOpts := []auth.ServiceOption{
		auth.WithServerResolver(s.Resolver), auth.WithDialPolicy(s.DialFor), auth.WithAccess(s.Rules),
		// Failed sign-ins and wrong two-factor codes are slowed per address
		// and per client IP; a limit with attempts 0 is off
		// and was warned about when the configuration loaded.
		auth.WithLimits(s.OperatorConfig.Limits()),
		auth.WithBackground(s.Jobs),
	}
	// The brands given to hosts, domains and people, kept in the database
	// and read again on each change; none until the database is up.
	s.Brands = brand.NewStore(s.OperatorConfig)
	// The admin app's settings over the file's: the file's alone until the
	// database is up, then put in force through OperatorConfig, which every
	// part of the server reads.
	s.OperatorSettings = settings.NewStore(s.OperatorConfig, s.Keys.Webmail, s.Keys.Admin)
	// The human check for sign-in and the forgotten-password form, as the
	// admin app or the file sets it, read on each use.
	s.HumanCheck = turnstile.NewLive(s.OperatorSettings.HumanCheck)
	s.pagePolicy = []web.Option{web.WithHumanCheck(s.HumanCheck.On)}
	s.DomainSenders = s.Bundled.DomainSender()
	s.SystemMail = NewSystemMailer(s.OperatorConfig, s.DialFor, s.Logger, s.Brands.BrandForPerson, s.OperatorSettings, s.DomainSenders)
	authOpts = append(authOpts, AccountAccessOptions(s.OperatorConfig, s.Logger, s.Brands.BrandForPerson, s.SystemMail)...)
	authOpts = append(authOpts, s.Bundled.AuthOptions(s.Resolver)...)
	// With the bundled server's identity service, its mailboxes sign in with
	// tokens and keep no password; idStore gets the database below.
	var idStore *IdentityStore
	s.IdTokens, idStore, err = s.Bundled.IdentityTokens(s.Logger, s.Keys.Webmail.Keyring)
	if err != nil {
		s.Logger.Error("could not set up the bundled mail server's identity service", "error", err)
		os.Exit(1)
	}
	// With it, the bundled server makes and sends Eigenpost's own mail, in
	// the looks and languages handed to it.
	s.Bundled.UseServerMail(s.OperatorConfig, s.Brands.Given, s.Logger)
	s.SystemMail.Server = s.Bundled.ServerMail()
	if service == Admin {
		s.Brands.OnChange(s.Bundled.ServerMail().HandOverLooks)
	}

	if s.IdTokens != nil {
		authOpts = append(authOpts, auth.WithIdentity(s.IdTokens), auth.WithSecondFactorRequired(s.Bundled.SecondFactorRequired()),
			// A person skipped for tokens that couldn't be renewed is moved
			// with the ones their sign-in just gave.
			auth.WithSignedIn(func(userID string) {
				if s.SignedIn != nil {
					s.SignedIn(userID)
				}
				s.Notices.Announce(s.Jobs, changes.SignedIn, userID)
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
	s.Closer = &ConnectionCloser{}
	// statuses keeps each account's credential status in step with the
	// logins made with its stored password, and stops those logins while
	// the server refuses it. Its store is set once SetupAuth succeeds,
	// before the server starts; the pool's login hook only runs during
	// requests.
	s.Statuses = NewCredentialStatuses(s.Logger)
	if s.IdTokens != nil {
		s.Statuses.Setup = s.IdTokens.SetupRequired
	}
	poolCfg.Logger = s.Logger
	// Every login the pool performs -- for a request, a watch, a probe,
	// a reconnect or a replacement -- goes through statuses.
	poolCfg.StartLogin = s.Statuses.Start
	s.IMAPPool = pool.New(poolCfg)
	s.Closer.Pool = s.IMAPPool
	s.Closer.statuses = s.Statuses
	authOpts = append(authOpts, auth.WithConnectionCloser(s.Closer))
	s.Logger.Info("imap connection pool on", "perAccount", poolCfg.PerAccount, "maxTotal", poolCfg.MaxTotal, "idleTimeout", poolCfg.IdleTimeout.String())

	// SieveFinder fills in missing Sieve settings at sign-in, add-account
	// and an account's first Sieve request.
	s.Tokens, err = loadTokens(s.Logger, service)
	if err != nil {
		s.Logger.Error("could not load the access token key", "error", err)
		os.Exit(1)
	}
	var ok bool
	s.DBPool, s.AuthService, s.Store, s.SieveFinder, ok = SetupAuth(s.Logger, s.Keys.Webmail.Keyring, s.Tokens, s.Resolver, authOpts...)
	healthDB = s.DBPool
	if ok {
		s.DomainSenders.UseChecks(&mailadmin.PostgresChecks{Pool: s.DBPool})
	}

	if !ok {
		return s
	}
	s.Notices = changes.New(s.DBPool, s.Logger)
	s.Closer.notices = s.Notices
	s.Bundled.UseDatabase(s.DBPool, s.Notices)
	s.Bundled.FirstRefresh(s.Resolver, s.Logger)
	go s.Resolver.KeepBundledFresh(s.Jobs)
	if err := s.shareTokenKey(); err != nil {
		s.Logger.Error("could not share the access token key", "error", err)
		os.Exit(1)
	}
	s.Notices.On(changes.User, s.Closer.closeUser)
	s.Notices.On(changes.Account, func(ctx context.Context, accountID string) error {
		if s.AccountChanged != nil {
			s.AccountChanged(accountID)
		}
		return s.Closer.closeAccount(ctx, accountID)
	})
	s.Notices.On(changes.Choices, func(_ context.Context, userID string) error {
		if s.ChoicesChanged != nil {
			s.ChoicesChanged(userID)
		}
		return nil
	})
	s.Notices.On(changes.SignedIn, func(_ context.Context, userID string) error {
		if s.SignedIn != nil {
			s.SignedIn(userID)
		}
		return nil
	})
	s.Notices.On(changes.Domains, func(ctx context.Context, _ string) error { return s.Resolver.Refresh(ctx) })
	s.Notices.On(changes.Settings, func(ctx context.Context, _ string) error { return s.OperatorSettings.Reload(ctx) })
	s.Notices.On(changes.Brands, func(ctx context.Context, _ string) error { return s.Brands.Reload(ctx) })
	if afterDatabase != nil {
		afterDatabase(s)
	}
	if err := s.OperatorSettings.Open(context.Background(), &settings.PostgresRows{Pool: s.DBPool}); err != nil {
		s.Logger.Error("could not read the admin app's settings; the operator file's are used", "error", err)
	}
	// DBPool is closed explicitly at the end of main, after the HTTP
	// server and the IMAP pool: a defer would be skipped by os.Exit.
	s.Statuses.Store, s.Statuses.Keyring = s.Store, s.Keys.Webmail.Keyring
	if idStore != nil {
		if err := idStore.UseDatabase(s.Store, s.DBPool); err != nil {
			s.Logger.Error("could not set up the bundled mail server's identity service", "error", err)
			os.Exit(1)
		}
	}
	s.Bundled.ServerMail().useDatabase(s.DBPool)
	if service == Admin {
		go s.Bundled.ServerMail().handOverLanguages("")
	}
	// Brands live in the admin app; the operator file's are copied in once.
	if err := s.Brands.Open(context.Background(), &brand.PostgresRows{Pool: s.DBPool}); err != nil {
		s.Logger.Error("could not read the brands; none is shown until a restart reads them", "error", err)
	} else if service == Admin {
		if err := s.Brands.CopyFileBrands(context.Background(), s.Logger); err != nil {
			s.Logger.Error("could not copy the operator file's brands into the admin app", "error", err)
		}
	}

	// Accounts at Google and Microsoft sign in with access tokens renewed
	// from their stored grant. The set is the operator file's
	// registrations with the dashboard's over them, swapped when an
	// administrator changes one.
	providers, err := BuildProviders(s.OperatorConfig)
	if err != nil {
		s.Logger.Error("could not set up sign-in through the providers (providers in EIGENPOST_CONFIG)", "error", err)
		os.Exit(1)
	}
	s.ProviderSet = provider.NewSet(providers)
	s.ProviderSettings = provider.NewStore(s.OperatorConfig, s.Keys.Webmail.Keyring, s.ProviderSet)
	if err := s.ProviderSettings.Open(context.Background(), &provider.PostgresSettings{Pool: s.DBPool}); err != nil {
		s.Logger.Error("could not read the dashboard's sign-in providers; the operator file's are used", "error", err)
	}
	s.Notices.On(changes.Providers, func(ctx context.Context, _ string) error { return s.ProviderSettings.Reload(ctx) })
	s.Grants = ProviderTokens(s.Logger, s.ProviderSet, s.Store, s.Keys.Webmail.Keyring)
	s.Closer.grants = s.Grants
	s.Closer.identity = s.IdTokens
	s.Creds = MailCredentials{Keyring: s.Keys.Webmail.Keyring, Tokens: s.Grants, Identity: s.IdTokens, BundledIMAPHost: s.Bundled.IMAPHost()}

	// Every access-token request is checked against the rules in force;
	// a refused User's sessions end. Session lookups get the same check
	// inside the auth service.
	s.AccessCheck = api.AccessCheck{Access: s.Rules, Service: s.AuthService, SecureCookies: SecureCookies()}

	return s
}
