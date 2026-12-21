package adminapi

import (
	"context"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// NewInvitationHandlers serves administrators' invitations. The service checks
// the administrator role on every call. domains returns the domains the form
// may offer, sorted; the operator configuration decides them. Every change is
// written to activity.
func NewInvitationHandlers(service auth.Service, domains func() []string, activity ActivityLog) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/invitations", handleListInvitations(service, domains))
	mux.HandleFunc("POST /api/v1/admin/invitations", handleCreateInvitation(service, activity))
	mux.HandleFunc("POST /api/v1/admin/invitations/{id}/resend", handleInvitationAction(service, service.ResendInvitation, "invitation.resend", activity))
	mux.HandleFunc("DELETE /api/v1/admin/invitations/{id}", handleInvitationAction(service, service.CancelInvitation, "invitation.remove", activity))
	return mux
}

func invitationJSON(i auth.Invitation) map[string]any {
	return map[string]any{
		"id": i.ID, "address": i.Address, "recoveryAddress": i.RecoveryAddress,
		"createdAt": i.CreatedAt.Format(time.RFC3339), "expiresAt": i.ExpiresAt.Format(time.RFC3339), "state": i.State,
	}
}

func handleListInvitations(service auth.Service, domains func() []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		available, err := service.InvitationsAvailable(r.Context(), inviter(caller))
		if err != nil {
			api.WriteInvitationError(w, err)
			return
		}
		if !available {
			api.WriteInvitationError(w, auth.ErrInvitationsOff)
			return
		}
		list, err := service.ListInvitations(r.Context(), inviter(caller))
		if err != nil {
			api.WriteInvitationError(w, err)
			return
		}
		out := make([]map[string]any, 0, len(list))
		for _, i := range list {
			out = append(out, invitationJSON(i))
		}
		offered := []string{}
		if domains != nil {
			offered = append(offered, domains()...)
		}
		api.WriteJSON(w, http.StatusOK, map[string]any{"invitations": out, "domains": offered})
	}
}

type createInvitationBody struct {
	Address         string `json:"address"`
	RecoveryAddress string `json:"recoveryAddress"`
}

func handleCreateInvitation(service auth.Service, activity ActivityLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		var req createInvitationBody
		if !api.DecodeJSON(w, r, &req, api.InvalidRequestBody) {
			return
		}
		invitation, err := service.CreateInvitation(r.Context(), inviter(caller), req.Address, req.RecoveryAddress)
		if err != nil {
			api.WriteInvitationError(w, err)
			return
		}
		audit(r, activity, caller.ID, "invitation.add", invitation.Address)
		api.WriteJSON(w, http.StatusCreated, invitationJSON(invitation))
	}
}

// handleInvitationAction runs action on the path's invitation and writes
// activityAction, naming the invitation by its address, read first since
// removing it takes it away.
func handleInvitationAction(service auth.Service, action func(ctx context.Context, by auth.Inviter, id string) error, activityAction string, activity ActivityLog) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		caller, ok := api.UserFromContext(r.Context())
		if !ok {
			api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
			return
		}
		id := r.PathValue("id")
		invitations, err := service.ListInvitations(r.Context(), inviter(caller))
		if err != nil {
			api.WriteInvitationError(w, err)
			return
		}
		target := id
		for _, i := range invitations {
			if i.ID == id {
				target = i.Address
			}
		}
		if err := action(r.Context(), inviter(caller), id); err != nil {
			api.WriteInvitationError(w, err)
			return
		}
		audit(r, activity, caller.ID, activityAction, target)
		w.WriteHeader(http.StatusNoContent)
	}
}

// inviter is the signed-in administrator; where the request came to doesn't
// matter, since an administrator may invite for any domain from any address.
func inviter(caller auth.User) auth.Inviter {
	return auth.Inviter{AdminUserID: caller.ID}
}
