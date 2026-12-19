// Package api implements the part of Eigenpost's REST contract the services share, and the helpers
// their handlers write with.
//
// auth_handlers.go, accounts_handlers.go, twofactor_handlers.go, factors.go and
// account_access_handlers.go expose the auth package's Service as sign-in and the person's own
// account: login/logout/session, accounts and their credentials, second factors, passwords and
// recovery, documented in docs/api/accounts.md and docs/api/access.md. auth_middleware.go's
// RequireAccessToken and RequireAccountOwnership gate every other handler, the webmail's
// (package webmailapi) and the admin app's (package adminapi), behind a valid session and
// per-account ownership.
package api
