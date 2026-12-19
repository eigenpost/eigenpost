package main

import (
	"context"
	"os"
	"time"

	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/changes"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/webmail/server/webmailapi"
)

// mountSignIn serves what both halves need: signing in and out, the person's own security, accounts
// and preferences.
func (s *server) mountSignIn() {
	// A user's notification stream reads their choices again after
	// they change their preferences or accounts; hub is set below,
	// before the server starts.
	// Push's stream for the user, ended by turning notifications off,
	// opens again so it sees whether they are back on.
	tellNotifications := func(userID string) {
		if s.hub != nil {
			s.hub.ChoicesChanged(userID)
		}
		if s.pushManager != nil {
			s.pushManager.Ensure(userID)
		}
	}
	choicesChanged := webmailapi.AfterChange(func(userID string) {
		s.bundled.serverMail().languageChanged(userID)
		tellNotifications(userID)
		s.notices.Announce(s.jobs, changes.Choices, userID)
	})
	s.notices.On(changes.Choices, func(_ context.Context, userID string) error {
		tellNotifications(userID)
		return nil
	})

	// The client IP the limits count comes from X-Forwarded-For only on
	// connections from a trustProxy range.
	s.mux.Handle("/api/v1/auth/", api.NewAuthHandlers(s.authService, secureCookies(), api.WithBrands(s.brands.BrandForPerson), api.WithWebmail(s.operatorConfig.Webmail),
		// Sign-in on the admin app's host admits administrators only.
		api.WithAdminHost(s.operatorConfig.IsAdminHost), api.WithHumanCheck(s.humanCheckLive.Verifier)))

	// Every access-token request is checked against the rules in force;
	// a refused User's sessions end. Session lookups get the same check
	// inside the auth service.
	s.accessCheck = api.AccessCheck{Access: s.rules, Service: s.authService, SecureCookies: secureCookies()}

	// --- Two-factor authentication wiring ---
	//
	// Every 2FA endpoint the caller manages for their own account
	// (enroll/verify/disable/regenerate) requires RequireAccessToken,
	// same as GET/POST /api/v1/accounts above -- auth.Service's own
	// methods are scoped to the authenticated userID.
	// GET /api/v1/auth/session checks the session cookie itself
	// (registered inside NewAuthHandlers) -- the two-tier auth design's
	// deliberate exception, since that endpoint is the sole means of
	// refreshing an access token and so must stay cookie-authenticated.
	// POST /api/v1/auth/login/2fa is deliberately NOT wrapped here: it
	// authenticates via the pending-login token carried in its own
	// request body, not a session cookie, and
	// is registered inside NewAuthHandlers alongside login/logout/
	// session instead.
	twoFactorHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(api.NewTwoFactorHandlers(s.authService))
	s.mux.Handle("POST /api/v1/auth/2fa/enroll", twoFactorHandler)
	s.mux.Handle("POST /api/v1/auth/2fa/verify", twoFactorHandler)
	s.mux.Handle("POST /api/v1/auth/2fa/disable", twoFactorHandler)
	s.mux.Handle("POST /api/v1/auth/2fa/recovery-codes/regenerate", twoFactorHandler)
	// A primary mailbox on the bundled server keeps its second factors
	// there; these routes are the only ones open while one must be set up.
	factors := api.Factors{Auth: s.authService, Required: s.bundled.secondFactorRequired(), SecureCookies: secureCookies()}
	if s.idTokens != nil {
		factors.Service = s.idTokens
	}
	factorHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(api.NewFactorHandlers(factors))
	for _, route := range api.FactorRoutes {
		s.mux.Handle(route, factorHandler)
	}

	// Changing a password is the caller's own, like two-factor above.
	accountAccessHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(api.NewAccountAccessHandlers(s.authService))
	s.mux.Handle("GET /api/v1/auth/password", accountAccessHandler)
	s.mux.Handle("POST /api/v1/auth/password", accountAccessHandler)
	s.mux.Handle("GET /api/v1/auth/verify", accountAccessHandler)
	s.mux.Handle("POST /api/v1/auth/verify", accountAccessHandler)
	s.mux.Handle("POST /api/v1/auth/verify/email", accountAccessHandler)
	s.mux.Handle("POST /api/v1/auth/verify/passkey", accountAccessHandler)
	s.mux.Handle("GET /api/v1/auth/recovery-address", accountAccessHandler)
	s.mux.Handle("PUT /api/v1/auth/recovery-address", accountAccessHandler)
	// The person's own sign-ins, and signing out everywhere else.
	signInsHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(api.NewSignInsHandlers(s.authService))
	for _, pattern := range api.SignInsRoutes {
		s.mux.Handle(pattern, signInsHandler)
	}
	// Signed out: forgetting a password, and the links Eigenpost mails.
	// Signing in through Google and Microsoft: the routes are there only
	// when the operator configured a provider.
	s.providerHandlers = mountProviderRoutes(s.mux, s.logger, s.providerSet, s.operatorConfig, s.rules, s.authService, s.keys.webmail.Keyring, s.grants, secureCookies())

	accountRecoveryHandler := api.NewAccountRecoveryHandlers(s.authService, secureCookies(), s.providerSet.Names, s.rules, s.operatorConfig.IsAdminHost, s.humanCheckLive.Verifier)
	s.mux.Handle("GET /api/v1/auth/options", accountRecoveryHandler)
	s.mux.Handle("POST /api/v1/auth/password/forgot", accountRecoveryHandler)
	s.mux.Handle("POST /api/v1/auth/password/reset", accountRecoveryHandler)
	s.mux.Handle("POST /api/v1/auth/recovery-address/confirm", accountRecoveryHandler)
	s.mux.Handle("POST /api/v1/auth/invitations/accept", accountRecoveryHandler)
	s.mux.Handle("POST /api/v1/auth/set-password", accountRecoveryHandler)
	s.mux.Handle("POST /api/v1/auth/set-password/check", accountRecoveryHandler)

	// --- Account management wiring ---
	//
	// GET/POST /api/v1/accounts and DELETE /api/v1/accounts/{accountID}
	// need only RequireAccessToken, not the RequireAccountOwnership check
	// below: auth.Service.ListAccounts/AddAccount/RemoveAccount are
	// already scoped/owner-checked internally
	// (RemoveAccount's own store.GetMailAccount(ctx, userID, accountID)
	// call is the ownership check for DELETE). Registered as precise,
	// non-subtree patterns (matching the existing
	// coexistence pattern for "POST .../messages" and ".../sieve/"
	// alongside the broader "/api/v1/accounts/" IMAP subtree below):
	// "GET|POST /api/v1/accounts" (no trailing slash) only matches that
	// exact literal path, and "DELETE /api/v1/accounts/{accountID}" is
	// a distinct method+pattern from every GET pattern the IMAP subtree
	// registers one level deeper, so none of these collide.
	// PUT .../credentials needs no
	// RequireAccountOwnership wrapping either -- Service.
	// UpdateCredentials is itself scoped to (userID, accountID),
	// exactly like AddAccount/
	// RemoveAccount above.
	s.correspondentsCache = webmailapi.NewCorrespondentsCache()
	s.conversationIndexes = webmailapi.NewConversationIndexes()
	accountChanged := func(accountID string) {
		s.correspondentsCache.Forget(accountID)
		s.conversationIndexes.Forget(accountID)
	}
	s.notices.On(changes.Account, func(ctx context.Context, accountID string) error {
		accountChanged(accountID)
		return s.closer.closeAccount(ctx, accountID)
	})
	accountsHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(choicesChanged(api.NewAccountsHandlers(s.authService, api.WithAccountChanged(accountChanged))))
	s.mux.Handle("GET /api/v1/accounts", accountsHandler)
	s.mux.Handle("POST /api/v1/accounts", accountsHandler)
	s.mux.Handle("DELETE /api/v1/accounts/{accountID}", accountsHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/credentials", accountsHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/password", accountsHandler)
	s.mux.Handle("PUT /api/v1/accounts/{accountID}/signature-defaults", accountsHandler)

	// --- Preferences ---
	//
	// Per signed-in User like trusted senders: RequireAccessToken alone,
	// the Store methods are scoped to the token's User.
	preferencesHandler := api.RequireAccessToken(s.tokens, s.accessCheck)(choicesChanged(api.NewPreferencesHandlers(s.store)))
	s.mux.Handle("GET /api/v1/preferences", preferencesHandler)
	s.mux.Handle("PATCH /api/v1/preferences", preferencesHandler)

	// --- First-administrator bootstrap ---
	//
	// IsAdministrator is deliberately not self-service: an operator-set
	// env var promotes one already-existing User to administrator on
	// startup. Best-effort and non-fatal, matching this function's
	// existing degrade-gracefully convention -- a failure here must
	// never prevent the server from starting.
	if bootstrapAdmin := os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL"); bootstrapAdmin != "" {
		if address, err := config.NormalizeAddress(bootstrapAdmin); err != nil {
			s.logger.Warn("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL is not an email address")
		} else {
			bootstrapCtx, bootstrapCancel := context.WithTimeout(context.Background(), 10*time.Second)
			promoted, err := s.store.PromoteAdministratorByAddress(bootstrapCtx, address)
			bootstrapCancel()
			if err != nil {
				s.logger.Warn("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: failed to promote administrator", "error", err)
			} else if !promoted {
				s.logger.Info("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: nobody has signed in with that address yet; it becomes an administrator when it does")
			} else {
				s.logger.Info("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL: promoted matching User to administrator")
			}
		}
	}

}
