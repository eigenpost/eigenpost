package webmailapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/webmail/server/live"
)

// LiveEvents opens live-update subscriptions (live.Hub).
type LiveEvents interface {
	Subscribe(ctx context.Context, userID string, cfg imap.SessionConfig, folder, lastEventID string) (*live.Subscription, error)
	// Reachable reports whether the account's mail server answers, which
	// every stream is told when it opens.
	Reachable(accountID string) bool
}

// LiveConfigResolver resolves accountID to the IMAP settings and owning
// user a watch needs. It runs behind the ownership middleware, like
// ImapResolver.
type LiveConfigResolver func(ctx context.Context, accountID string) (userID string, cfg imap.SessionConfig, err error)

// EventsOption configures NewEventsHandler.
type EventsOption func(*eventsHandler)

// WithHeartbeat sets the interval of the stream's keep-alive comment
// (default 25 s).
func WithHeartbeat(d time.Duration) EventsOption {
	return func(h *eventsHandler) { h.heartbeat = d }
}

type eventsHandler struct {
	stream
	events  LiveEvents
	resolve LiveConfigResolver
}

// NewEventsHandler serves GET /api/v1/accounts/{accountID}/events?folder=:
// a text/event-stream of the open folder's changes.
func NewEventsHandler(events LiveEvents, resolve LiveConfigResolver, opts ...EventsOption) http.Handler {
	h := &eventsHandler{stream: newStream(), events: events, resolve: resolve}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

func (h *eventsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	folder := r.URL.Query().Get("folder")
	if folder == "" {
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "bad_request", "message": "folder query parameter is required"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		api.WriteInternalError(w, r, errors.New("api: events: response writer cannot stream"))
		return
	}

	userID, cfg, err := h.resolve(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeImapError(w, r, err)
		return
	}
	sub, err := h.events.Subscribe(r.Context(), userID, cfg, folder, r.Header.Get("Last-Event-ID"))
	if err != nil {
		if errors.Is(err, imap.ErrFolderGone) {
			api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "folder not found"})
			return
		}
		writeImapError(w, r, err)
		return
	}
	defer sub.Close()

	// Every stream starts with the account's server state; the hub then
	// sends only its changes. The subscription is already open, so no
	// change falls between the two.
	first := live.Event{Type: live.EventServer, Data: live.ServerData{Reachable: h.events.Reachable(cfg.AccountID)}}
	h.serve(w, r, flusher, sub, &first, nil, slog.Default().With("accountID", r.PathValue("accountID"), "folder", folder), "events")
}

// stream is what the folder and notification event streams share: the
// heartbeat and the clock that times the access token's end.
type stream struct {
	heartbeat time.Duration
	now       func() time.Time
}

func newStream() stream { return stream{heartbeat: 25 * time.Second, now: time.Now} }

// serve sends sub's events as a text/event-stream: first, when set, then
// each event, with a heartbeat comment in between. It ends with the
// request, with the subscription, after an event last says is the last, or
// when the access token runs out, then with a token-expired event so the
// client refreshes the token and reconnects (with Last-Event-ID). log
// carries the stream's fields and name starts its messages.
func (st stream) serve(w http.ResponseWriter, r *http.Request, flusher http.Flusher, sub *live.Subscription, first *live.Event, last func(live.Event) bool, log *slog.Logger, name string) {
	var expired <-chan time.Time
	if exp, ok := api.TokenExpiryFromContext(r.Context()); ok {
		t := time.NewTimer(max(exp.Sub(st.now()), 0))
		defer t.Stop()
		expired = t.C
	}

	header := w.Header()
	header.Set("Content-Type", "text/event-stream")
	header.Set("Cache-Control", "no-cache")
	header.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, ": connected\n\n"); err != nil {
		return
	}
	if first != nil {
		block, err := encodeEvent(*first)
		if err != nil {
			log.Error("api: "+name+": first event not encodable", "type", first.Type, "error", err)
			return
		}
		if _, err := w.Write(block); err != nil {
			return
		}
	}
	flusher.Flush()

	heartbeat := time.NewTicker(st.heartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-expired:
			if _, err := fmt.Fprint(w, "event: token-expired\ndata: {}\n\n"); err != nil {
				log.Warn("api: "+name+": writing token-expired event failed", "error", err)
				return
			}
			flusher.Flush()
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case ev, ok := <-sub.Events:
			if !ok {
				return // the watch or notifier ended; the client reconnects
			}
			block, err := encodeEvent(ev)
			if err != nil {
				log.Error("api: "+name+": event not encodable; skipped", "type", ev.Type, "error", err)
				continue
			}
			if _, err := w.Write(block); err != nil {
				return
			}
			flusher.Flush()
			if last != nil && last(ev) {
				return
			}
		}
	}
}

// encodeEvent renders one SSE event block. An event with ID 0
// (live.EventServer) is not part of the replayable sequence and gets no id
// line, so the client's Last-Event-ID stays on the last replayable event.
func encodeEvent(ev live.Event) ([]byte, error) {
	data, err := json.Marshal(ev.Data)
	if err != nil {
		return nil, fmt.Errorf("api: events: encode %s: %w", ev.Type, err)
	}
	if ev.ID == 0 {
		return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", ev.Type, data), nil
	}
	return fmt.Appendf(nil, "id: %d\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, data), nil
}
