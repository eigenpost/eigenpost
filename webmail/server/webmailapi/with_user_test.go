package webmailapi

import (
	"net/http"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// withUser wraps h in a middleware that puts user in the request context as
// RequireAccessToken would, so a handler's tests need no token.
func withUser(user auth.User, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(api.WithUserContext(r.Context(), user)))
	})
}
