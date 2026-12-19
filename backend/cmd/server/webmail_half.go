package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/eigenpost/webmail/core/server/api"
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

// mountWebmail serves the webmail's routes and runs its background work: live mail, push, scheduled
// sending and data moves.
func (s *server) mountWebmail() {
	// openUserMail opens a mail session for a user named outright, with no signed-in
	// request's ownership check, the same way resolveIMAPEngine opens one.
	openUserMail := func(ctx context.Context, userID, accountID string) (userMail, error) {
		account, err := s.store.GetMailAccount(ctx, userID, accountID)
		if err != nil {
			return nil, err
		}
		cfg, err := mailboxConfig(s.creds, s.dialFor, account)
		if err != nil {
			return nil, err
		}
		return s.imapPool.Lease(ctx, userID, cfg)
	}

	// Set further down, once what it needs is: the routes before use it only during requests.
	var hub *live.Hub
	var pushManager *push.Manager // nil while push is off
	correspondents, conversations := webmailapi.NewCorrespondentsCache(), webmailapi.NewConversationIndexes()
	s.accountChanged = func(accountID string) {
		correspondents.Forget(accountID)
		conversations.Forget(accountID)
	}
	// Push's stream for the user, ended by turning notifications off,
	// opens again so it sees whether they are back on.
	s.choicesChanged = func(userID string) {
		hub.ChoicesChanged(userID)
		if pushManager != nil {
			pushManager.Ensure(userID)
		}
	}
	// Push's streams end first, so their last positions are saved
	// before the hub stops reporting them.
	s.endStreams = func() {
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
	dataMoves := datamove.NewStore(s.dbPool)
	trustedSenders := webmailapi.NewMailServerTrustedSenders(s.store, trustedSendersOnServer(s.store, s.creds, openUserMail), dataMoves)
	trustedSendersHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewTrustedSendersHandlers(trustedSenders))
	s.mux.Handle("GET /api/v1/trusted-senders", trustedSendersHandler)
	s.mux.Handle("POST /api/v1/trusted-senders", trustedSendersHandler)
	s.mux.Handle("DELETE /api/v1/trusted-senders/{address}", trustedSendersHandler)

	// --- Contacts ---
	//
	// Per signed-in User, like trusted senders: the address book is the person's own.
	// On the bundled mox it is kept there, over CardDAV; for a Google account, at Google once allowed.
	contactsOnMox := newMoxContacts(s.operatorConfig, s.store, s.creds, s.dbPool, dataMoves)
	contactsAtGoogle := googleContacts{token: s.grants.Source, base: googleCardDAV, pool: s.dbPool, moves: dataMoves}
	contactsHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewContactsHandlers(contactsSource(s.operatorConfig, s.store, s.keys.webmail.Keyring, s.dbPool, contactsOnMox, contactsAtGoogle)))
	for _, route := range []string{
		"GET /api/v1/contacts/source", "GET /api/v1/contacts", "POST /api/v1/contacts",
		"PUT /api/v1/contacts/{id}", "DELETE /api/v1/contacts/{id}",
		"POST /api/v1/contacts/import", "GET /api/v1/contacts/export",
	} {
		s.mux.Handle(route, contactsHandler)
	}

	// --- Signatures ---
	//
	// Per signed-in User like trusted senders: RequireAccessToken alone,
	// the Store methods are scoped to the token's User.
	signaturesHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewSignaturesHandlers(s.store))
	s.mux.Handle("GET /api/v1/signatures", signaturesHandler)
	s.mux.Handle("POST /api/v1/signatures", signaturesHandler)
	s.mux.Handle("PUT /api/v1/signatures/{id}", signaturesHandler)
	s.mux.Handle("DELETE /api/v1/signatures/{id}", signaturesHandler)

	// RequireAccountOwnership resolves the caller's Mail Account with
	// an owner-scoped Store lookup and carries it in the request
	// context (api.AccountFromContext); the SMTP, Sieve and IMAP
	// resolvers below read it from there, so a request never depends
	// on state shared with another request.
	checkOwnership := api.AccountLookup(s.store.GetMailAccount)

	requireAuth := func(h http.Handler) http.Handler {
		return api.RequireAccessToken(s.tokens, s.accessCheck)(api.RequireAccountOwnership(checkOwnership)(h))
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
			account, err = s.store.GetMailAccount(ctx, user.ID, accountID)
			if err != nil {
				return auth.User{}, imap.SessionConfig{}, err
			}
		}
		cfg, err := mailboxConfig(s.creds, s.dialFor, account)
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
		lease, err := s.imapPool.Lease(ctx, user.ID, cfg)
		if err != nil {
			return nil, err
		}
		return lease, nil
	}
	// Calendars, live over CalDAV on each account's own server. Message
	// structures use them too, to place the invitations mail carries.
	calendars := newCalendarService(s.operatorConfig, discovery.NewSafeDialer(nil).DialContext, calendar.WithLogger(s.logger))
	calSources := calendarSources{
		operator:      s.operatorConfig,
		servesBundled: s.resolver.ServesBundled,
		user:          s.store.GetUserByID,
		token:         s.grants.Source,
	}
	openCalendars := calendarOpener(calendars, s.creds, calSources)
	// Deferred previews fetch over several pooled sessions at once.
	imapOpts := []webmailapi.ImapHandlersOption{webmailapi.WithInvitations(openCalendars), webmailapi.WithPreviewParallelism(webmailapi.PoolPreviewParallelism(s.imapPool))}
	if s.store != nil {
		imapOpts = append(imapOpts, webmailapi.WithAuthservID(authservFor(s.operatorConfig, s.store)))
	}
	// Drafts an assistant wrote carry its name in lists and when opened.
	var listOpts []webmailapi.ImapHandlersOption
	if assistantStore, ok := s.store.(auth.AssistantStore); ok {
		listOpts = append(listOpts, webmailapi.WithDraftAuthors(auth.NewAssistants(assistantStore)))
	}
	// One Muter for the lists and the live hub: replies to muted
	// conversations are muted as they arrive, or at the next list.
	muter := live.NewMuter()
	listOpts = append(listOpts, webmailapi.WithMuter(muter))
	imapOpts = append(imapOpts, listOpts...)
	// Bundled accounts' Rejects and report folders, named in the folder list and kept
	// quiet by the live hub; their junk settings.
	bundledMailboxes := s.bundled.mailboxes()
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
	s.mux.Handle("/api/v1/accounts/", requireAuth(webmailapi.NewImapHandlers(resolveMailEngine, imapOpts...)))

	// --- Live updates ---
	//
	// One hub watches the folders open in browsers, on watch sessions
	// from the pool.
	//
	// --- Web Push ---
	//
	// Pushes need the hub's notifiers. The device routes are mounted either way: with push off they
	// say so, and a browser can still remove its device.
	pushStore := push.NewStore(s.dbPool)
	pushConfig := webmailapi.PushConfig{
		Devices:     pushStore,
		CurrentUser: s.authService.CurrentUser,
		Origin:      pushOrigin(s.operatorConfig),
	}
	switch {
	case !s.operatorConfig.PushEnabled():
		s.logger.Info("push notifications off (push: false)")
	default:
		keysCtx, keysCancel := context.WithTimeout(context.Background(), 10*time.Second)
		keys, err := pushKeys(keysCtx, pushStore, s.keys.webmail.Keyring)
		keysCancel()
		if err != nil {
			s.logger.Warn("push notifications off: reading the push keys failed", "error", err)
			break
		}
		pushManager = push.NewManager(pushStore, push.NewSender(s.logger), keys, pushPreferences(s.store, s.brands.BrandForPerson), s.logger)
		pushConfig.Enabled, pushConfig.PublicKey, pushConfig.Watcher = true, keys.PublicKeyString(), pushManager
		s.statuses.push = pushManager
	}
	pushHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewPushHandlers(pushConfig))
	s.mux.Handle("GET /api/v1/push/key", pushHandler)
	s.mux.Handle("PUT /api/v1/push/devices", pushHandler)
	s.mux.Handle("DELETE /api/v1/push/devices", pushHandler)

	// A watch restarting after an error reads the account's current
	// credentials; one whose account is gone ends.
	// A notifier started for push resumes where the last one stood,
	// and reports where it stands as it goes.
	var resumeFor func(userID string) map[string]map[string]live.FolderPosition
	hubOpts := []live.HubOption{live.WithResolver(liveWatchResolver(s.store.GetMailAccount, s.creds, s.dialFor)), live.WithMuter(muter)}
	if pushManager != nil {
		resumeFor = pushManager.ResumeFor
		hubOpts = append(hubOpts, live.WithNotifyProgress(pushManager.Progress))
	}
	hubOpts = append(hubOpts, quietBundledFolders(bundledMailboxes, s.store.GetMailAccount)...)
	hubOpts = append(hubOpts, live.WithNotifySource(notifySource(s.authService, s.store, s.creds, s.dialFor, resumeFor)))
	hub = live.NewHub(live.Config{}, s.imapPool, s.logger, hubOpts...)
	s.closer.hub = hub
	if pushManager != nil {
		pushManager.Start(context.Background(), hub)
	}
	resolveLiveConfig := func(ctx context.Context, accountID string) (string, imap.SessionConfig, error) {
		user, cfg, err := resolveIMAPConfig(ctx, accountID, true)
		return user.ID, cfg, err
	}
	s.mux.Handle("GET /api/v1/accounts/{accountID}/events", requireAuth(webmailapi.NewEventsHandler(hub, resolveLiveConfig)))

	// Junk settings, on the bundled server only.
	junkHandler := requireAuth(webmailapi.NewJunkHandlers(bundledMailboxes))
	s.mux.Handle("GET /api/v1/accounts/{accountID}/junk", junkHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/junk", junkHandler)

	// New mail across every account of the user: per user, so the
	// access token alone, like the preferences.
	s.mux.Handle("GET /api/v1/notifications/events", api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewNotificationsHandler(hub)))

	// One AccountLocks shared by the draft
	// endpoints and the send endpoint's draft removal, so a send and a
	// concurrent autosave of the same draft are ordered.
	draftLocks := webmailapi.NewAccountLocks()
	draftsHandler := requireAuth(webmailapi.NewDraftHandlers(resolveIMAPEngine, draftLocks))
	s.mux.Handle("POST /api/v1/accounts/{accountID}/drafts", draftsHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)
	s.mux.Handle("DELETE /api/v1/accounts/{accountID}/drafts/{uid}", draftsHandler)

	// Address suggestions from recent Sent and INBOX mail.
	s.mux.Handle("GET /api/v1/accounts/{accountID}/correspondents", requireAuth(webmailapi.NewCorrespondentsHandlers(s.authService, resolveIMAPEngine, correspondents)))

	// Conversation rows and one message's conversation, from a
	// per-folder index dropped with the account (accountChanged above).
	conversationsHandler := requireAuth(webmailapi.NewConversationHandlers(s.authService, resolveIMAPEngine, conversations, listOpts...))
	s.mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/conversations", conversationsHandler)
	s.mux.Handle("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/conversation", conversationsHandler)

	resolveSMTPConfig := smtpConfigResolver(s.creds, s.dialFor)
	sender := &smtp.Client{Logger: s.logger}
	s.mux.Handle("POST /api/v1/accounts/{accountID}/messages", requireAuth(webmailapi.NewSmtpHandlers(sender, resolveSMTPConfig, resolveIMAPEngine, draftLocks)))

	// --- Scheduled send ---
	//
	// Messages wait in the account's Scheduled folder and the scheduler
	// sends them with nobody signed in, on sessions from the pool. It
	// starts after the hub and stops before it.
	var notifier schedule.Notifier
	if pushManager != nil {
		notifier = pushManager
	}
	scheduleStore := schedule.NewStore(s.dbPool)
	accounts := scheduleAccounts{getAccount: s.store.GetMailAccount, creds: s.creds, dialFor: s.dialFor, pool: s.imapPool}
	var scheduleOpts []schedule.Option
	if s.idTokens != nil {
		// Mailboxes on the bundled mox: mox holds their scheduled mail.
		scheduleOpts = append(scheduleOpts, schedule.WithHold(s.idTokens, func(ctx context.Context, userID, accountID string) (bool, error) {
			account, err := s.store.GetMailAccount(ctx, userID, accountID)
			if err != nil {
				return false, err
			}
			return s.creds.signsInWithTokens(account), nil
		}))
	}
	scheduler := schedule.New(scheduleStore, accounts, sender, notifier, s.logger, scheduleOpts...)
	scheduler.Start(context.Background())
	s.stopSending = scheduler.Stop
	scheduledHandler := requireAuth(webmailapi.NewScheduledHandlers(scheduleStore, scheduler, resolveSMTPConfig, resolveIMAPEngine, draftLocks))
	s.mux.Handle("POST /api/v1/accounts/{accountID}/scheduled", scheduledHandler)
	s.mux.Handle("GET /api/v1/accounts/{accountID}/scheduled", scheduledHandler)
	s.mux.Handle("POST /api/v1/accounts/{accountID}/scheduled/{uid}/send", scheduledHandler)
	s.mux.Handle("POST /api/v1/accounts/{accountID}/scheduled/{uid}/cancel", scheduledHandler)

	// --- Data moved to the bundled mox ---
	//
	// Waiting scheduled messages, trusted senders and contacts kept here
	// before mox could keep them are handed to it, for everyone, in the
	// background.
	if s.idTokens != nil {
		dataMove := datamove.New(dataMoves, scheduler, trustedSenders, contactsOnMox, s.logger)
		s.signedIn = dataMove.SignedIn
		go dataMove.Run(s.jobs)
	}

	resolveSieveConfig := sieveConfigResolver(s.creds, s.dialFor, sieveSources{
		operator:        s.operatorConfig,
		finder:          s.sieveFinder,
		user:            s.store.GetUserByID,
		bundledIMAPHost: s.bundled.imapHost(),
		bundledSieve:    s.bundled.sieve(),
	})
	s.sievePool = &sieve.Pool{Logger: s.logger}
	s.closer.sieve = s.sievePool
	manager := s.sievePool
	s.mux.Handle("/api/v1/accounts/{accountID}/sieve/", requireAuth(webmailapi.NewSieveHandlers(manager, resolveSieveConfig)))

	// The auto-reply, a block Eigenpost owns in the active Sieve
	// script, behind the same checks as the script routes; on a Google or
	// Microsoft account, Gmail's or Graph's own.
	autoReplyHandler := requireAuth(webmailapi.NewAutoReplyHandlers(manager, resolveSieveConfig, s.authService, webmailapi.WithProviderAutoReply(s.grants)))
	s.mux.Handle("GET /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/auto-reply", autoReplyHandler)

	// Filter rules, a block Eigenpost owns in its own script, behind the
	// same checks as the script routes; Trash comes from the IMAP roles. On a
	// Google or Microsoft account, Gmail's filters or Outlook's inbox rules.
	filtersHandler := requireAuth(webmailapi.NewFiltersHandlers(manager, resolveSieveConfig, resolveIMAPEngine, webmailapi.WithProviderFilters(s.grants)))
	s.mux.Handle("GET /api/v1/accounts/{accountID}/filters", filtersHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/filters", filtersHandler)
	s.mux.Handle("POST /api/v1/accounts/{accountID}/filters/activate", filtersHandler)

	// Calendars and invitations behind the same checks. Calendar mail
	// goes through the account's normal send, so Sent keeps a copy.
	calendarHandler := requireAuth(webmailapi.NewCalendarHandlers(openCalendars, webmailapi.CalendarMail{
		Sender: sender,
		SMTP:   resolveSMTPConfig,
		IMAP:   resolveIMAPEngine,
	}))
	for _, route := range webmailapi.CalendarRoutes {
		s.mux.Handle(route, calendarHandler)
	}
	// A provider account's person allows a feature's access (calendar, auto-reply) at first use.
	s.mux.Handle("POST /api/v1/accounts/{accountID}/provider-access", requireAuth(http.HandlerFunc(s.providerHandlers.ProviderAccess)))
	// A phone's calendar is set up from a link the phone opens without signing in, so the
	// link carries its own sealed proof. It is a page of the webmail, outside /api; as a
	// route of its own it wins over the pages' catch-all below.
	phoneSetup := webmailapi.CalendarPhoneSetup{
		Sealer: s.keys.webmail.Keyring,
		Open:   openCalendars,
		Lookup: checkOwnership,
		Origin: phoneLinkOrigin(s.operatorConfig, secureCookies()),
	}
	s.mux.Handle(webmailapi.PhoneLinkRoute, requireAuth(webmailapi.NewPhoneLinkHandler(phoneSetup)))
	s.mux.Handle(webmailapi.CalendarSetupRoute, webmailapi.NewCalendarSetupHandler(phoneSetup))
	// App passwords for the person's phones and mail apps, made at the
	// bundled server's identity service with the mailbox's own token.
	appPasswords := webmailapi.AppPasswords{Grants: s.authService, CalDAV: calSources.deviceCalDAV}
	if s.idTokens != nil {
		appPasswords.Service = s.idTokens
	}
	appPasswordHandler := requireAuth(webmailapi.NewAppPasswordHandlers(appPasswords))
	for _, route := range webmailapi.AppPasswordRoutes {
		s.mux.Handle(route, appPasswordHandler)
	}
	// An iPhone, iPad or Mac gets its app password inside a profile, from a link it
	// opens without signing in, as the calendar's phone setup does. Links close within
	// minutes, and their app password goes with them when it was never used.
	deviceLinks := devicesetup.NewStore(s.dbPool)
	deviceSetup := webmailapi.DeviceSetup{
		Grants: s.authService,
		Links:  deviceLinks,
		Sealer: s.keys.webmail.Keyring,
		Origin: phoneLinkOrigin(s.operatorConfig, secureCookies()),
	}
	deviceCloser := devicesetup.Closer{Links: deviceLinks, Logger: s.logger}
	if s.idTokens != nil {
		deviceSetup.Service = s.idTokens
		deviceCloser.AppPasswords = s.idTokens
	}
	s.mux.Handle(webmailapi.AppleLinkRoute, requireAuth(webmailapi.NewAppleLinkHandler(deviceSetup)))
	s.mux.Handle(webmailapi.DeviceSetupRoute, webmailapi.NewDeviceSetupHandler(deviceSetup))
	go deviceCloser.Run(s.jobs)
	// Calendar accounts linked without mail, each looked up for the signed-in user only.
	calendarStore := calendar.NewStore(s.dbPool, s.keys.webmail.Keyring, auth.CalendarLinkPasswordColumn)
	calendarLinkHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewCalendarLinkHandlers(webmailapi.CalendarLinks{
		Store:   calendarStore,
		Service: calendars,
		// Plain HTTP only to a calendar server the configuration names, such as a test server.
		AllowHTTP: func(host string) bool {
			return s.operatorConfig.TrustedHost(host) || s.operatorConfig.CalendarHost(host)
		},
	}))
	for _, route := range webmailapi.CalendarLinkRoutes {
		s.mux.Handle(route, calendarLinkHandler)
	}
	// Calendar links subscribed to, fetched only through the guarded dialer: a link is
	// typed in by anyone, so it may never reach the private network, even after a redirect.
	feeds := calendar.NewFeeds(discovery.NewSafeDialer(nil).DialContext, calendar.WithFeedLogger(s.logger))
	calendarSubscriptionHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewCalendarSubscriptionHandlers(webmailapi.CalendarSubscriptions{
		Store: calendarStore,
		Feeds: feeds,
	}))
	for _, route := range webmailapi.CalendarSubscriptionRoutes {
		s.mux.Handle(route, calendarSubscriptionHandler)
	}
	// Calendar files linked from mail are read once through the same dialer, kept nowhere.
	s.mux.Handle(webmailapi.CalendarFileReadRoute, api.RequireAccessToken(s.tokens, s.accessCheck)(webmailapi.NewCalendarFileHandler(feeds)))

	// An assistant's call carries no signed-in request, so its mail session is opened for the
	// connection's user named outright, as for trusted senders.
	resolveForAssistant := func(ctx context.Context, userID, accountID string) (mcp.MailReader, error) {
		return openUserMail(ctx, userID, accountID)
	}
	if err := mountAssistants(assistantDeps{
		brandFor:     s.brands.BrandForPerson,
		brandForHost: s.brands.BrandForHost,
		mux:          s.mux,
		operator:     s.operatorConfig,
		service:      s.authService,
		store:        s.store,
		dbPool:       s.dbPool,
		requireUser: func(h http.Handler) http.Handler {
			return api.RequireAccessToken(s.tokens, s.accessCheck)(h)
		},
		resolve:    resolveForAssistant,
		draftLocks: draftLocks,
		jobs:       s.jobs,
		logger:     s.logger,
	}); err != nil {
		s.logger.Error("could not start assistant connections", "error", err)
		os.Exit(1)
	}
}
