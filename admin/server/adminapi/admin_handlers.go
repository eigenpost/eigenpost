package adminapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/recovery"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// NewAdminHandlers builds an http.Handler serving the administrator-only
// account-recovery endpoints from docs/api/accounts.md#administrators:
// POST /api/v1/admin/users/{userID}/2fa/disable and
// GET /api/v1/admin/recovery-actions. Every handler here
// requires an authenticated caller (UserFromContext, set by RequireAccessToken
// -- see admin/server/adminapp's wiring); whether that caller
// is actually an administrator is re-verified by auth.Service
// (ErrNotAdministrator), never trusted from the request here -- this handler
// layer only maps that sentinel to the documented 403 administrator_required
// response. Turning someone's two-factor off is written to recoveries and
// activity.
func NewAdminHandlers(service auth.Service, recoveries RecoveryLog, activity ActivityLog) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("POST /api/v1/admin/users/{userID}/2fa/disable", handleAdminDisableTwoFactor(service, recoveries, activity))
	mux.HandleFunc("GET /api/v1/admin/recovery-actions", handleListRecoveryActions(service, recoveries))

	return mux
}

// RecoveryLog keeps the audit trail of administrators' recovery actions.
type RecoveryLog interface {
	Add(ctx context.Context, r recovery.Record) error
	List(ctx context.Context) ([]recovery.Record, error)
}

func handleAdminDisableTwoFactor(service auth.Service, recoveries RecoveryLog, activity ActivityLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		targetUserID := r.PathValue("userID")

		err := service.AdminDisableTwoFactor(r.Context(), caller.ID, targetUserID)
		// Recorded last, so the trail only holds actions that took effect.
		if err == nil {
			err = recoveries.Add(r.Context(), recovery.Record{
				AdministratorUserID: caller.ID, AffectedUserID: targetUserID, Action: recovery.ActionDisableTwoFactor,
			})
		}
		if err != nil {
			if errors.Is(err, auth.ErrNotAdministrator) {
				api.WriteJSON(w, http.StatusForbidden, map[string]any{
					"error":   "administrator_required",
					"message": err.Error(),
				})
				return
			}
			// Any other failure is answered as targetUserID not existing,
			// with the contract's 404 Not Found.
			api.WriteJSON(w, http.StatusNotFound, map[string]any{
				"error":   "not_found",
				"message": "user not found",
			})
			return
		}

		// The person's address names them in the activity log; their id
		// stands in if they can't be read back.
		target := targetUserID
		if user, err := service.GetUser(r.Context(), targetUserID); err != nil {
			slog.Default().WarnContext(r.Context(), "admin: reading back the person whose two-factor was turned off failed", "userID", targetUserID, "error", err)
		} else {
			target = user.SignInSubject()
		}
		audit(r, activity, caller.ID, "user.disable_2fa", target, "userID", targetUserID)
		w.WriteHeader(http.StatusNoContent)
	}
}

// recoveryActionResponse mirrors one entry of the
// GET /api/v1/admin/recovery-actions "actions" list shape.
type recoveryActionResponse struct {
	ID                  string    `json:"id"`
	AdministratorUserID string    `json:"administratorUserId"`
	AffectedUserID      string    `json:"affectedUserId"`
	Action              string    `json:"action"`
	CreatedAt           time.Time `json:"createdAt"`
}

func toRecoveryActionResponse(r recovery.Record) recoveryActionResponse {
	return recoveryActionResponse{
		ID:                  r.ID,
		AdministratorUserID: r.AdministratorUserID,
		AffectedUserID:      r.AffectedUserID,
		Action:              r.Action,
		CreatedAt:           r.CreatedAt,
	}
}

func handleListRecoveryActions(service auth.Service, recoveries RecoveryLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}

		err := service.RequireAdministrator(r.Context(), caller.ID)
		var records []recovery.Record
		if err == nil {
			records, err = recoveries.List(r.Context())
		}
		if err != nil {
			if errors.Is(err, auth.ErrNotAdministrator) {
				api.WriteJSON(w, http.StatusForbidden, map[string]any{
					"error":   "administrator_required",
					"message": err.Error(),
				})
				return
			}
			api.WriteJSON(w, http.StatusInternalServerError, map[string]any{
				"error":   "internal_error",
				"message": err.Error(),
			})
			return
		}

		out := make([]recoveryActionResponse, 0, len(records))
		for _, rec := range records {
			out = append(out, toRecoveryActionResponse(rec))
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"actions": out})
	}
}
