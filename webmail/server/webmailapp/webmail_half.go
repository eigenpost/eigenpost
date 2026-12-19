package webmailapp

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/app"
	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/discovery"
	"github.com/eigenpost/webmail/core/server/imap"
	"github.com/eigenpost/webmail/core/server/sieve"
	"github.com/eigenpost/webmail/core/server/smtp"
	"github.com/eigenpost/webmail/webmail/server/calendar"
	"github.com/eigenpost/webmail/webmail/server/datamove"
	"github.com/eigenpost/webmail/webmail/server/devicesetup"
	"github.com/eigenpost/webmail/webmail/server/live"
	"github.com/eigenpost/webmail/webmail/server/mcp"
	"github.com/eigenpost/webmail/webmail/server/push"
	"github.com/eigenpost/webmail/webmail/server/schedule"
	"github.com/eigenpost/webmail/webmail/server/webmailapi"
)

// Mount serves the webmail's routes and runs its background work: live mail, push, scheduled
// sending and data moves.
func Mount(s *app.Server) {
	// openUserMail opens a mail session for a user named outright, with no signed-in
	// request's ownership check, the same way resolveIMAPEngine opens one.
	openUserMail := func(ctx context.Context, userID, accountID string) (userMail, error) {
		account, err := s.Store.GetMailAccount(ctx, userID, accountID)
		if err != nil {
			return nil, err
		}
		cfg, err := mailboxConfig(s.Creds, s.DialFor, account)
		if err != nil {
			return nil, err
		}
		return s.IMAPPool.Lease(ctx, userID, cfg)
	}

	// Set further down, once what it needs is: the routes before use it only during requests.
	var hub *live.Hub
	var pushManager *push.Manager // nil while push is off
	correspondents, conversations := webmailapi.NewCorrespondentsCache(), webmailapi.NewConversationIndexes()
	s.AccountChanged = func(accountID string) {
		correspondents.Forget(accountID)
		conversations.Forget(accountID)
	}
	// Push's stream for the user, ended by turning notifications off,
	// opens again so it sees whether they are back on.
	s.ChoicesChanged = func(userID string) {
		hub.ChoicesChanged(userID)
		if pushManager != nil {
			pushManager.Ensure(userID)
		}
	}
	// Push's streams end first, so their last positions are saved
	// before the hub stops reporting them.
	s.EndStreams = func() {
		if pushManager != nil {
			pushManager.Close()
		}
		hub.Close()
	}

	// --- Trusted senders ---
	//
	// Per signed-in User, not per mail account, so RequireAccessToken
	// alone: the Store methods are scoped to the token's User. On the
	// bundled server they live with the primary account (METADATA).
	// A list still in the database is copied to mox before it is first
	// read there, so it never shows empty for not having moved yet.
	dataMoves := datamove.NewStore(s.DBPool)
	trustedSenders := webmailapi.NewMailServerTrustedSenders(s.Store, trustedSendersOnServer(s.Store, s.Creds, openUserMail), dataMoves)
	trustedSendersHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewTrustedSendersHandlers(trustedSenders))
	s.Mux.Handle("GET /api/v1/trusted-senders", trustedSendersHandler)
	s.Mux.Handle("POST /api/v1/trusted-senders", trustedSendersHandler)
	s.Mux.Handle("DELETE /api/v1/trusted-senders/{address}", trustedSendersHandler)

	// --- Contacts ---
	//
	// Per signed-in User, like trusted senders: the address book is the person's own.
	// On the bundled mox it is kept there, over CardDAV; for a Google account, at Google once allowed.
	contactsOnMox := newMoxContacts(s.OperatorConfig, s.Store, s.Creds, s.DBPool, dataMoves)
	contactsAtGoogle := googleContacts{token: s.Grants.Source, base: googleCardDAV, pool: s.DBPool, moves: dataMoves}
	contactsHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewContactsHandlers(contactsSource(s.OperatorConfig, s.Store, s.Keys.Webmail.Keyring, s.DBPool, contactsOnMox, contactsAtGoogle)))
	for _, route := range []string{
		"GET /api/v1/contacts/source", "GET /api/v1/contacts", "POST /api/v1/contacts",
		"PUT /api/v1/contacts/{id}", "DELETE /api/v1/contacts/{id}",
		"POST /api/v1/contacts/import", "GET /api/v1/contacts/export",
	} {
		s.Mux.Handle(route, contactsHandler)
	}

	// --- Signatures ---
	//
	// Per signed-in User like trusted senders: RequireAccessToken alone,
	// the Store methods are scoped to the token's User.
	signaturesHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewSignaturesHandlers(s.Store))
	s.Mux.Handle("GET /api/v1/signatures", signaturesHandler)
	s.Mux.Handle("POST /api/v1/signatures", signaturesHandler)
	s.Mux.Handle("PUT /api/v1/signatures/{id}", signaturesHandler)
	s.Mux.Handle("DELETE /api/v1/signatures/{id}", signaturesHandler)

	// RequireAccountOwnership resolves the caller's Mail Account with
	// an owner-scoped Store lookup and carries it in the request
	// context (api.AccountFromContext); the SMTP, Sieve and IMAP
	// resolvers below read it from there, so a request never depends
	// on state shared with another request.
	checkOwnership := api.AccountLookup(s.Store.GetMailAccount)

	requireAuth := func(h http.Handler) http.Handler {
		return api.RequireAccessToken(s.Tokens, s.AccessCheck)(api.RequireAccountOwnership(checkOwnership)(h))
	}

	// resolveIMAPConfig returns the caller and their account's IMAP
	// settings; shared by the request resolver and the live-events
	// stream below. fresh forces a Store lookup instead of the account
	// the ownership middleware put in the request context: the live
	// stream outlives its request, so it reads current credentials.
	resolveIMAPConfig := func(ctx context.Context, accountID string, fresh bool) (auth.User, imap.SessionConfig, error) {
		user, ok := api.UserFromContext(ctx)
		if !ok {
			return auth.User{}, imap.SessionConfig{}, fmt.Errorf("auth: no authenticated user in request context")
		}
		account, ok := requestAccount(ctx, accountID)
		if fresh || !ok {
			var err error
			account, err = s.Store.GetMailAccount(ctx, user.ID, accountID)
			if err != nil {
				return auth.User{}, imap.SessionConfig{}, err
			}
		}
		cfg, err := mailboxConfig(s.Creds, s.DialFor, account)
		if err != nil {
			return auth.User{}, imap.SessionConfig{}, err
		}
		return user, cfg, nil
	}

	resolveIMAPEngine := func(ctx context.Context, accountID string) (imap.Engine, error) {
		user, cfg, err := resolveIMAPConfig(ctx, accountID, false)
		if err != nil {
			return nil, err
		}
		lease, err := s.IMAPPool.Lease(ctx, user.ID, cfg)
		if err != nil {
			return nil, err
		}
		return lease, nil
	}
	// Calendars, live over CalDAV on each account's own server. Message
	// structures use them too, to place the invitations mail carries.
	calendars := newCalendarService(s.OperatorConfig, discovery.NewSafeDialer(nil).DialContext, calendar.WithLogger(s.Logger))
	calSources := calendarSources{
		operator:      s.OperatorConfig,
		servesBundled: s.Resolver.ServesBundled,
		user:          s.Store.GetUserByID,
		token:         s.Grants.Source,
	}
	openCalendars := calendarOpener(calendars, s.Creds, calSources)
	// Deferred previews fetch over several pooled sessions at once.
	imapOpts := []webmailapi.ImapHandlersOption{webmailapi.WithInvitations(openCalendars), webmailapi.WithPreviewParallelism(webmailapi.PoolPreviewParallelism(s.IMAPPool))}
	if s.Store != nil {
		imapOpts = append(imapOpts, webmailapi.WithAuthservID(authservFor(s.OperatorConfig, s.Store)))
	}
	// Drafts an assistant wrote carry its name in lists and when opened.
	var listOpts []webmailapi.ImapHandlersOption
	if assistantStore, ok := s.Store.(auth.AssistantStore); ok {
		listOpts = append(listOpts, webmailapi.WithDraftAuthors(auth.NewAssistants(assistantStore)))
	}
	// One Muter for the lists and the live hub: replies to muted
	// conversations are muted as they arrive, or at the next list.
	muter := live.NewMuter()
	listOpts = append(listOpts, webmailapi.WithMuter(muter))
	imapOpts = append(imapOpts, listOpts...)
	// Bundled accounts' Rejects and report folders, named in the folder list and kept
	// quiet by the live hub; their junk settings.
	bundledMailboxes := mailboxesOf(s.Bundled)
	imapOpts = append(imapOpts, webmailapi.WithBundledMailboxes(bundledMailboxes))
	// The mail endpoints' moves are told to the live hub (set up below),
	// so mail the person puts back in a folder isn't
	// announced as new.
	resolveMailEngine := func(ctx context.Context, accountID string) (imap.Engine, error) {
		engine, err := resolveIMAPEngine(ctx, accountID)
		if err != nil {
			return nil, err
		}
		return live.RecordMoves(engine, hub, accountID), nil
	}
	s.Mux.Handle("/api/v1/accounts/", requireAuth(webmailapi.NewImapHandlers(resolveMailEngine, imapOpts...)))

	// --- Live updates ---
	//
	// One hub watches the folders open in browsers, on watch sessions
	// from the pool.
	//
	// --- Web Push ---
	//
	// Pushes need the hub's notifiers. The device routes are mounted either way: with push off they
	// say so, and a browser can still remove its device.
	pushStore := push.NewStore(s.DBPool)
	pushConfig := webmailapi.PushConfig{
		Devices:     pushStore,
		CurrentUser: s.AuthService.CurrentUser,
		Origin:      pushOrigin(s.OperatorConfig),
	}
	switch {
	case !s.OperatorConfig.PushEnabled():
		s.Logger.Info("push notifications off (push: false)")
	default:
		keysCtx, keysCancel := context.WithTimeout(context.Background(), 10*time.Second)
		keys, err := pushKeys(keysCtx, pushStore, s.Keys.Webmail.Keyring)
		keysCancel()
		if err != nil {
			s.Logger.Warn("push notifications off: reading the push keys failed", "error", err)
			break
		}
		pushManager = push.NewManager(pushStore, push.NewSender(s.Logger), keys, pushPreferences(s.Store, s.Brands.BrandForPerson), s.Logger)
		pushConfig.Enabled, pushConfig.PublicKey, pushConfig.Watcher = true, keys.PublicKeyString(), pushManager
		s.Statuses.Push = pushManager
	}
	pushHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewPushHandlers(pushConfig))
	s.Mux.Handle("GET /api/v1/push/key", pushHandler)
	s.Mux.Handle("PUT /api/v1/push/devices", pushHandler)
	s.Mux.Handle("DELETE /api/v1/push/devices", pushHandler)

	// A watch restarting after an error reads the account's current
	// credentials; one whose account is gone ends.
	// A notifier started for push resumes where the last one stood,
	// and reports where it stands as it goes.
	var resumeFor func(userID string) map[string]map[string]live.FolderPosition
	hubOpts := []live.HubOption{live.WithResolver(liveWatchResolver(s.Store.GetMailAccount, s.Creds, s.DialFor)), live.WithMuter(muter)}
	if pushManager != nil {
		resumeFor = pushManager.ResumeFor
		hubOpts = append(hubOpts, live.WithNotifyProgress(pushManager.Progress))
	}
	hubOpts = append(hubOpts, quietBundledFolders(bundledMailboxes, s.Store.GetMailAccount)...)
	hubOpts = append(hubOpts, live.WithNotifySource(notifySource(s.AuthService, s.Store, s.Creds, s.DialFor, resumeFor)))
	hub = live.NewHub(live.Config{}, s.IMAPPool, s.Logger, hubOpts...)
	s.Closer.Hub = hub
	if pushManager != nil {
		pushManager.Start(context.Background(), hub)
	}
	resolveLiveConfig := func(ctx context.Context, accountID string) (string, imap.SessionConfig, error) {
		user, cfg, err := resolveIMAPConfig(ctx, accountID, true)
		return user.ID, cfg, err
	}
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/events", requireAuth(webmailapi.NewEventsHandler(hub, resolveLiveConfig)))

	// Junk settings, on the bundled server only.
	junkHandler := requireAuth(webmailapi.NewJunkHandlers(bundledMailboxes))
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/junk", junkHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/junk", junkHandler)

	// New mail across every account of the user: per user, so the
	// access token alone, like the preferences.
	s.Mux.Handle("GET /api/v1/notifications/events", api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewNotificationsHandler(hub)))

	// One AccountLocks shared by the draft
	// endpoints and the send endpoint's draft removal, so a send and a
	// concurrent autosave of the same draft are ordered.
	draftLocks := webmailapi.NewAccountLocks()
	draftsHandler := requireAuth(webmailapi.NewDraftHandlers(resolveIMAPEngine, draftLocks))
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/drafts", draftsHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)
	s.Mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)

	// Address suggestions from recent Sent and INBOX mail.
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/correspondents", requireAuth(webmailapi.NewCorrespondentsHandlers(s.AuthService, resolveIMAPEngine, correspondents)))

	// Conversation rows and one message's conversation, from a
	// per-folder index dropped with the account (AccountChanged above).
	conversationsHandler := requireAuth(webmailapi.NewConversationHandlers(s.AuthService, resolveIMAPEngine, conversations, listOpts...))
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/conversations", conversationsHandler)
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/conversation", conversationsHandler)

	resolveSMTPConfig := smtpConfigResolver(s.Creds, s.DialFor)
	sender := &smtp.Client{Logger: s.Logger}
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/messages", requireAuth(webmailapi.NewSmtpHandlers(sender, resolveSMTPConfig, resolveIMAPEngine, draftLocks)))

	// --- Scheduled send ---
	//
	// Messages wait in the account's Scheduled folder and the scheduler
	// sends them with nobody signed in, on sessions from the pool. It
	// starts after the hub and stops before it.
	var notifier schedule.Notifier
	if pushManager != nil {
		notifier = pushManager
	}
	scheduleStore := schedule.NewStore(s.DBPool)
	accounts := scheduleAccounts{getAccount: s.Store.GetMailAccount, creds: s.Creds, dialFor: s.DialFor, pool: s.IMAPPool}
	var scheduleOpts []schedule.Option
	if s.IdTokens != nil {
		// Mailboxes on the bundled mox: mox holds their scheduled mail.
		scheduleOpts = append(scheduleOpts, schedule.WithHold(s.IdTokens, func(ctx context.Context, userID, accountID string) (bool, error) {
			account, err := s.Store.GetMailAccount(ctx, userID, accountID)
			if err != nil {
				return false, err
			}
			return s.Creds.SignsInWithTokens(account), nil
		}))
	}
	scheduler := schedule.New(scheduleStore, accounts, sender, notifier, s.Logger, scheduleOpts...)
	scheduler.Start(context.Background())
	s.StopSending = scheduler.Stop
	scheduledHandler := requireAuth(webmailapi.NewScheduledHandlers(scheduleStore, scheduler, resolveSMTPConfig, resolveIMAPEngine, draftLocks))
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/scheduled", scheduledHandler)
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/scheduled", scheduledHandler)
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/scheduled/{uid}/send", scheduledHandler)
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel", scheduledHandler)

	// --- Data moved to the bundled mox ---
	//
	// Waiting scheduled messages, trusted senders and contacts kept here
	// before mox could keep them are handed to it, for everyone, in the
	// background.
	if s.IdTokens != nil {
		dataMove := datamove.New(dataMoves, scheduler, trustedSenders, contactsOnMox, s.Logger)
		s.SignedIn = dataMove.SignedIn
		go dataMove.Run(s.Jobs)
	}

	resolveSieveConfig := sieveConfigResolver(s.Creds, s.DialFor, sieveSources{
		operator:        s.OperatorConfig,
		finder:          s.SieveFinder,
		user:            s.Store.GetUserByID,
		bundledIMAPHost: s.Bundled.IMAPHost(),
		bundledSieve:    s.Bundled.Sieve(),
	})
	s.SievePool = &sieve.Pool{Logger: s.Logger}
	s.Closer.Sieve = s.SievePool
	manager := s.SievePool
	s.Mux.Handle("/api/v1/accounts/{accountID}/sieve/", requireAuth(webmailapi.NewSieveHandlers(manager, resolveSieveConfig)))

	// The auto-reply, a block Eigenpost owns in the active Sieve
	// script, behind the same checks as the script routes; on a Google or
	// Microsoft account, Gmail's or Graph's own.
	autoReplyHandler := requireAuth(webmailapi.NewAutoReplyHandlers(manager, resolveSieveConfig, s.AuthService, webmailapi.WithProviderAutoReply(s.Grants)))
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)

	// Filter rules, a block Eigenpost owns in its own script, behind the
	// same checks as the script routes; Trash comes from the IMAP roles. On a
	// Google or Microsoft account, Gmail's filters or Outlook's inbox rules.
	filtersHandler := requireAuth(webmailapi.NewFiltersHandlers(manager, resolveSieveConfig, resolveIMAPEngine, webmailapi.WithProviderFilters(s.Grants)))
	s.Mux.Handle("GET /api/v1/accounts/{accountID}/filters", filtersHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/filters", filtersHandler)
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/filters/activate", filtersHandler)

	// Calendars and invitations behind the same checks. Calendar mail
	// goes through the account's normal send, so Sent keeps a copy.
	calendarHandler := requireAuth(webmailapi.NewCalendarHandlers(openCalendars, webmailapi.CalendarMail{
		Sender: sender,
		SMTP:   resolveSMTPConfig,
		IMAP:   resolveIMAPEngine,
	}))
	for _, route := range webmailapi.CalendarRoutes {
		s.Mux.Handle(route, calendarHandler)
	}
	// A provider account's person allows a feature's access (calendar, auto-reply) at first use.
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/provider-access", requireAuth(http.HandlerFunc(s.ProviderHandlers.ProviderAccess)))
	// A phone's calendar is set up from a link the phone opens without signing in, so the
	// link carries its own sealed proof. It is a page of the webmail, outside /api; as a
	// route of its own it wins over the pages' catch-all below.
	phoneSetup := webmailapi.CalendarPhoneSetup{
		Sealer: s.Keys.Webmail.Keyring,
		Open:   openCalendars,
		Lookup: checkOwnership,
		Origin: phoneLinkOrigin(s.OperatorConfig, app.SecureCookies()),
	}
	s.Mux.Handle(webmailapi.PhoneLinkRoute, requireAuth(webmailapi.NewPhoneLinkHandler(phoneSetup)))
	s.Mux.Handle(webmailapi.CalendarSetupRoute, webmailapi.NewCalendarSetupHandler(phoneSetup))
	// App passwords for the person's phones and mail apps, made at the
	// bundled server's identity service with the mailbox's own token.
	appPasswords := webmailapi.AppPasswords{Grants: s.AuthService, CalDAV: calSources.deviceCalDAV}
	if s.IdTokens != nil {
		appPasswords.Service = s.IdTokens
	}
	appPasswordHandler := requireAuth(webmailapi.NewAppPasswordHandlers(appPasswords))
	for _, route := range webmailapi.AppPasswordRoutes {
		s.Mux.Handle(route, appPasswordHandler)
	}
	// An iPhone, iPad or Mac gets its app password inside a profile, from a link it
	// opens without signing in, as the calendar's phone setup does. Links close within
	// minutes, and their app password goes with them when it was never used.
	deviceLinks := devicesetup.NewStore(s.DBPool)
	deviceSetup := webmailapi.DeviceSetup{
		Grants: s.AuthService,
		Links:  deviceLinks,
		Sealer: s.Keys.Webmail.Keyring,
		Origin: phoneLinkOrigin(s.OperatorConfig, app.SecureCookies()),
	}
	deviceCloser := devicesetup.Closer{Links: deviceLinks, Logger: s.Logger}
	if s.IdTokens != nil {
		deviceSetup.Service = s.IdTokens
		deviceCloser.AppPasswords = s.IdTokens
	}
	s.Mux.Handle(webmailapi.AppleLinkRoute, requireAuth(webmailapi.NewAppleLinkHandler(deviceSetup)))
	s.Mux.Handle(webmailapi.DeviceSetupRoute, webmailapi.NewDeviceSetupHandler(deviceSetup))
	go deviceCloser.Run(s.Jobs)
	// Calendar accounts linked without mail, each looked up for the signed-in user only.
	calendarStore := calendar.NewStore(s.DBPool, s.Keys.Webmail.Keyring, auth.CalendarLinkPasswordColumn)
	calendarLinkHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewCalendarLinkHandlers(webmailapi.CalendarLinks{
		Store:   calendarStore,
		Service: calendars,
		// Plain HTTP only to a calendar server the configuration names, such as a test server.
		AllowHTTP: func(host string) bool {
			return s.OperatorConfig.TrustedHost(host) || s.OperatorConfig.CalendarHost(host)
		},
	}))
	for _, route := range webmailapi.CalendarLinkRoutes {
		s.Mux.Handle(route, calendarLinkHandler)
	}
	// Calendar links subscribed to, fetched only through the guarded dialer: a link is
	// typed in by anyone, so it may never reach the private network, even after a redirect.
	feeds := calendar.NewFeeds(discovery.NewSafeDialer(nil).DialContext, calendar.WithFeedLogger(s.Logger))
	calendarSubscriptionHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewCalendarSubscriptionHandlers(webmailapi.CalendarSubscriptions{
		Store: calendarStore,
		Feeds: feeds,
	}))
	for _, route := range webmailapi.CalendarSubscriptionRoutes {
		s.Mux.Handle(route, calendarSubscriptionHandler)
	}
	// Calendar files linked from mail are read once through the same dialer, kept nowhere.
	s.Mux.Handle(webmailapi.CalendarFileReadRoute, api.RequireAccessToken(s.Tokens, s.AccessCheck)(webmailapi.NewCalendarFileHandler(feeds)))

	// An assistant's call carries no signed-in request, so its mail session is opened for the
	// connection's user named outright, as for trusted senders.
	resolveForAssistant := func(ctx context.Context, userID, accountID string) (mcp.MailReader, error) {
		return openUserMail(ctx, userID, accountID)
	}
	if err := mountAssistants(assistantDeps{
		brandFor:     s.Brands.BrandForPerson,
		brandForHost: s.Brands.BrandForHost,
		mux:          s.Mux,
		operator:     s.OperatorConfig,
		service:      s.AuthService,
		store:        s.Store,
		dbPool:       s.DBPool,
		requireUser: func(h http.Handler) http.Handler {
			return api.RequireAccessToken(s.Tokens, s.AccessCheck)(h)
		},
		resolve:    resolveForAssistant,
		draftLocks: draftLocks,
		jobs:       s.Jobs,
		logger:     s.Logger,
	}); err != nil {
		s.Logger.Error("could not start assistant connections", "error", err)
		os.Exit(1)
	}
}
