package webmailapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// TrustedSenderStore is the part of auth.Store the trusted-senders routes
// use. Every method is scoped to the User it is given.
type TrustedSenderStore interface {
	ListTrustedSenders(ctx context.Context, userID string) ([]auth.TrustedSender, error)
	AddTrustedSender(ctx context.Context, userID string, address string) error
	RemoveTrustedSender(ctx context.Context, userID string, address string) error
}

// NewTrustedSendersHandlers serves the signed-in User's trusted senders,
// whose mail shows remote images: GET and POST /api/v1/trusted-senders and DELETE
// /api/v1/trusted-senders/{address}. Mount it behind RequireAccessToken; the
// User always comes from the request context, never from the request, so a
// User only ever reads or changes their own list.
func NewTrustedSendersHandlers(store TrustedSenderStore) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/trusted-senders", handleListTrustedSenders(store))
	mux.HandleFunc("POST /api/v1/trusted-senders", handleAddTrustedSender(store))
	mux.HandleFunc("DELETE /api/v1/trusted-senders/{address}", handleRemoveTrustedSender(store))
	return mux
}

type trustedSenderJSON struct {
	Address   string    `json:"address"`
	CreatedAt time.Time `json:"createdAt,omitzero"` // absent for a list kept on the mail server
}

type trustedSenderRequestBody struct {
	Address string `json:"address"`
}

func handleListTrustedSenders(store TrustedSenderStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		senders, err := store.ListTrustedSenders(r.Context(), user.ID)
		if err != nil {
			writeTrustedSendersError(w, r, "list", err)
			return
		}

		out := make([]trustedSenderJSON, 0, len(senders))
		for _, s := range senders {
			out = append(out, trustedSenderJSON{Address: s.Address, CreatedAt: s.CreatedAt})
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"senders": out})
	}
}

func handleAddTrustedSender(store TrustedSenderStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		var req trustedSenderRequestBody
		if !api.DecodeJSON(w, r, &req, api.InvalidRequestBody) {
			return
		}
		address, err := normalizeTrustedEntry(req.Address)
		if errors.Is(err, errFreeMailDomain) {
			api.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "free_mail_domain",
				"message": "anyone can have an address at this domain",
			})
			return
		}
		if err != nil {
			api.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "invalid_request",
				"message": "address is not a valid email address or @domain",
			})
			return
		}

		err = store.AddTrustedSender(r.Context(), user.ID, address)
		if errors.Is(err, ErrTooManyTrustedSenders) {
			api.WriteJSON(w, http.StatusBadRequest, map[string]any{
				"error":   "too_many",
				"message": "at most 1000 trusted senders",
			})
			return
		}
		if err != nil {
			writeTrustedSendersError(w, r, "add", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleRemoveTrustedSender answers 204 whether or not the address or
// @domain was there. An entry that doesn't normalise can't be in the list
// either, so it is also 204, with nothing removed.
func handleRemoveTrustedSender(store TrustedSenderStore) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		address, err := normalizeTrustedEntry(r.PathValue("address"))
		if err != nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if err := store.RemoveTrustedSender(r.Context(), user.ID, address); err != nil {
			writeTrustedSendersError(w, r, "remove", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// writeTrustedSendersError logs a store failure and answers 500
// internal_error without the database's error text.
func writeTrustedSendersError(w http.ResponseWriter, r *http.Request, op string, err error) {
	slog.Default().ErrorContext(r.Context(), "api: trusted senders: "+op+" failed", "error", err)
	api.WriteJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": "trusted senders: " + op + " failed",
	})
}
