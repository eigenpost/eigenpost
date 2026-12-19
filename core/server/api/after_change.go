package api

import "net/http"

// AfterChange calls changed with the signed-in user's id after a request
// that changes something (not GET or HEAD) succeeds. Mount it inside
// RequireAccessToken. It tells the user's notification stream that their
// preferences or accounts changed.
func AfterChange(changed func(userID string)) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			rec := &StatusRecorder{ResponseWriter: w, Status: http.StatusOK}
			next.ServeHTTP(rec, r)
			if rec.Status < 200 || rec.Status >= 300 {
				return
			}
			if user, ok := UserFromContext(r.Context()); ok {
				changed(user.ID)
			}
		})
	}
}
