package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/eigenpost/webmail/backend/internal/live"
)

// NotificationEvents opens notification streams (live.Hub).
type NotificationEvents interface {
	Notifications(ctx context.Context, userID string) (*live.Subscription, error)
}

type notificationsHandler struct {
	stream
	events NotificationEvents
}

// NewNotificationsHandler serves GET /api/v1/notifications/events: a
// text/event-stream of new mail and unread counts across every account of
// the signed-in user. Mount it behind RequireAccessToken.
func NewNotificationsHandler(events NotificationEvents) http.Handler {
	return &notificationsHandler{stream: newStream(), events: events}
}

func (h *notificationsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, ok := UserFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeInternalError(w, r, errors.New("api: notifications: response writer cannot stream"))
		return
	}

	sub, err := h.events.Notifications(r.Context(), user.ID)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeInternalError(w, r, fmt.Errorf("api: notifications: open stream: %w", err))
		return
	}
	defer sub.Close()
	// Turning notifications off ends the stream.
	h.serve(w, r, flusher, sub, nil, func(ev live.Event) bool { return ev.Type == live.EventOff }, slog.Default(), "notifications")
}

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
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			if rec.status < 200 || rec.status >= 300 {
				return
			}
			if user, ok := UserFromContext(r.Context()); ok {
				changed(user.ID)
			}
		})
	}
}
