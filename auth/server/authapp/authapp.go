// Package authapp is auth's half of the server: what api.AuthRoutes names.
package authapp

import (
	"net/http"

	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/app"
	"github.com/eigenpost/webmail/core/server/changes"
)

// Mount serves signing in and out, and each person's own security, accounts and preferences.
func Mount(s *app.Server) {
	// A user's notification stream reads their choices again after
	// they change their preferences or accounts.
	choicesChanged := api.AfterChange(func(userID string) {
		s.Bundled.ServerMail().LanguageChanged(userID)
		if s.ChoicesChanged != nil {
			s.ChoicesChanged(userID)
		}
		s.Notices.Announce(s.Jobs, changes.Choices, userID)
	})

	// The client IP the limits count comes from X-Forwarded-For only on
	// connections from a trustProxy range.
	s.Mux.Handle("/api/v1/auth/", api.NewAuthHandlers(s.AuthService, app.SecureCookies(), api.WithBrands(s.Brands.BrandForPerson), api.WithWebmail(s.OperatorConfig.Webmail),
		// Sign-in on the admin app's host admits administrators only.
		api.WithAdminHost(s.OperatorConfig.IsAdminHost), api.WithHumanCheck(s.HumanCheck.Verifier)))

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
	twoFactorHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(api.NewTwoFactorHandlers(s.AuthService))
	s.Mux.Handle("POST /api/v1/auth/2fa/enroll", twoFactorHandler)
	s.Mux.Handle("POST /api/v1/auth/2fa/verify", twoFactorHandler)
	s.Mux.Handle("POST /api/v1/auth/2fa/disable", twoFactorHandler)
	s.Mux.Handle("POST /api/v1/auth/2fa/recovery-codes/regenerate", twoFactorHandler)
	// A primary mailbox on the bundled server keeps its second factors
	// there; these routes are the only ones open while one must be set up.
	factors := api.Factors{Auth: s.AuthService, Required: s.Bundled.SecondFactorRequired(), SecureCookies: app.SecureCookies()}
	if s.IdTokens != nil {
		factors.Service = s.IdTokens
	}
	factorHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(api.NewFactorHandlers(factors))
	for _, route := range api.FactorRoutes {
		s.Mux.Handle(route, factorHandler)
	}

	// Changing a password is the caller's own, like two-factor above.
	accountAccessHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(api.NewAccountAccessHandlers(s.AuthService))
	s.Mux.Handle("GET /api/v1/auth/password", accountAccessHandler)
	s.Mux.Handle("POST /api/v1/auth/password", accountAccessHandler)
	s.Mux.Handle("GET /api/v1/auth/verify", accountAccessHandler)
	s.Mux.Handle("POST /api/v1/auth/verify", accountAccessHandler)
	s.Mux.Handle("POST /api/v1/auth/verify/email", accountAccessHandler)
	s.Mux.Handle("POST /api/v1/auth/verify/passkey", accountAccessHandler)
	s.Mux.Handle("GET /api/v1/auth/recovery-address", accountAccessHandler)
	s.Mux.Handle("PUT /api/v1/auth/recovery-address", accountAccessHandler)
	// The person's own sign-ins, and signing out everywhere else.
	signInsHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(api.NewSignInsHandlers(s.AuthService))
	for _, pattern := range api.SignInsRoutes {
		s.Mux.Handle(pattern, signInsHandler)
	}
	// Signed out: forgetting a password, and the links Eigenpost mails.
	// Signing in through Google and Microsoft: the routes are there only
	// when the operator configured a provider.
	providerHandlers := app.MountProviderRoutes(s.Mux, s.Logger, s.ProviderSet, s.OperatorConfig, s.Rules, s.AuthService, s.Keys.Webmail.Keyring, s.Grants, app.SecureCookies())

	accountRecoveryHandler := api.NewAccountRecoveryHandlers(s.AuthService, app.SecureCookies(), s.ProviderSet.Names, s.Rules, s.OperatorConfig.IsAdminHost, s.HumanCheck.Verifier)
	s.Mux.Handle("GET /api/v1/auth/options", accountRecoveryHandler)
	s.Mux.Handle("POST /api/v1/auth/password/forgot", accountRecoveryHandler)
	s.Mux.Handle("POST /api/v1/auth/password/reset", accountRecoveryHandler)
	s.Mux.Handle("POST /api/v1/auth/recovery-address/confirm", accountRecoveryHandler)
	s.Mux.Handle("POST /api/v1/auth/invitations/accept", accountRecoveryHandler)
	s.Mux.Handle("POST /api/v1/auth/set-password", accountRecoveryHandler)
	s.Mux.Handle("POST /api/v1/auth/set-password/check", accountRecoveryHandler)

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
	accountChanged := func(accountID string) {
		if s.AccountChanged != nil {
			s.AccountChanged(accountID)
		}
	}
	accountsHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(choicesChanged(api.NewAccountsHandlers(s.AuthService, api.WithAccountChanged(accountChanged))))
	s.Mux.Handle("GET /api/v1/accounts", accountsHandler)
	s.Mux.Handle("POST /api/v1/accounts", accountsHandler)
	s.Mux.Handle("DELETE /api/v1/accounts/{accountID}", accountsHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/credentials", accountsHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/password", accountsHandler)
	s.Mux.Handle("PUT /api/v1/accounts/{accountID}/signature-defaults", accountsHandler)
	// A provider account's person allows a feature's access (calendar, auto-reply) at first use.
	s.Mux.Handle("POST /api/v1/accounts/{accountID}/provider-access", api.RequireAccessToken(s.Tokens, s.AccessCheck)(
		api.RequireAccountOwnership(api.AccountLookup(s.Store.GetMailAccount))(http.HandlerFunc(providerHandlers.ProviderAccess))))

	// --- Preferences ---
	//
	// Per signed-in User like trusted senders: RequireAccessToken alone,
	// the Store methods are scoped to the token's User.
	preferencesHandler := api.RequireAccessToken(s.Tokens, s.AccessCheck)(choicesChanged(api.NewPreferencesHandlers(s.Store)))
	s.Mux.Handle("GET /api/v1/preferences", preferencesHandler)
	s.Mux.Handle("PATCH /api/v1/preferences", preferencesHandler)
}
