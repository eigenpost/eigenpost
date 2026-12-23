package adminapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/eigenpost/eigenpost/admin/server/upgrade"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
)

// UpgradeAuth is what the upgrade routes need from the auth service.
type UpgradeAuth interface {
	AdminCheck
	WithGrant(ctx context.Context, userID, token string, action auth.VerifyAction, do func(ctx context.Context) error) error
}

// UpgradeService is the root service on the server; *upgrade.Service is one.
type UpgradeService interface {
	Status(ctx context.Context, newest bool) (upgrade.Status, error)
	Start(ctx context.Context) (string, error)
}

// UpgradeAdmin is what the Updates page acts on.
type UpgradeAdmin struct {
	Auth     UpgradeAuth
	Service  UpgradeService
	Activity ActivityLog
	// Running is this app's own version, for a server without the service.
	Running string
	// NewVersion is the newer release the daily check found, for a server without the service.
	NewVersion func() (version, url string, ok bool)
	// Started is called once an upgrade runs.
	Started func()
}

// UpgradeAdminRoutes are the patterns NewUpgradeAdminHandlers serves.
var UpgradeAdminRoutes = []string{
	"GET /api/v1/admin/upgrade",
	"POST /api/v1/admin/upgrade",
}

// NewUpgradeAdminHandlers serves Eigenpost's own version and its upgrade.
func NewUpgradeAdminHandlers(d UpgradeAdmin) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(UpgradeAdminRoutes[0], adminOnly(d.Auth, d.status))
	mux.Handle(UpgradeAdminRoutes[1], adminOnly(d.Auth, d.start))
	return mux
}

// status answers the version in use, the newest one when asked with ?newest, and the last operation.
func (d UpgradeAdmin) status(w http.ResponseWriter, r *http.Request, _ string) {
	asked := r.URL.Query().Has("newest")
	checked := asked
	status, err := d.Service.Status(r.Context(), asked)
	var refused *upgrade.RefusedError
	if errors.As(err, &refused) && refused.Code == "newest_unknown" {
		checked = false
		status, err = d.Service.Status(r.Context(), false)
	}
	service := true
	if errors.Is(err, upgrade.ErrNoService) {
		service, checked, err = false, false, nil
		status = upgrade.Status{Version: d.Running}
		if version, url, ok := d.NewVersion(); ok {
			status.Newest = &upgrade.Release{Version: version, Notes: url}
		}
	}
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{
		"version": status.Version, "service": service, "checked": checked, "newest": status.Newest, "operation": status.Operation,
	})
}

// start upgrades to the newest release, once the administrator has verified.
func (d UpgradeAdmin) start(w http.ResponseWriter, r *http.Request, adminID string) {
	var body grantRequest
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	var version string
	err := d.Auth.WithGrant(r.Context(), adminID, body.Grant, auth.ActionUpgrade, func(ctx context.Context) error {
		var err error
		version, err = d.Service.Start(ctx)
		return err
	})
	var refused *upgrade.RefusedError
	switch {
	case errors.Is(err, auth.ErrVerificationRequired):
		api.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "verification_required", "message": "Verify again to continue."})
	case errors.Is(err, upgrade.ErrNoService):
		api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported", "message": "This server is upgraded by hand."})
	case errors.As(err, &refused) && refused.Code == "newest_unknown":
		api.WriteJSON(w, http.StatusBadGateway, map[string]any{"error": refused.Code, "message": refused.Message})
	case errors.As(err, &refused) && (refused.Code == "busy" || refused.Code == "newest" || refused.Code == "major"):
		api.WriteJSON(w, http.StatusConflict, map[string]any{"error": refused.Code, "message": refused.Message})
	case err != nil:
		api.WriteInternalError(w, r, err)
	default:
		audit(r, d.Activity, adminID, upgrade.ActionStart, version)
		d.Started()
		api.WriteJSON(w, http.StatusAccepted, map[string]string{"version": version})
	}
}

// grantRequest is a change that needs only its proof.
type grantRequest struct {
	Grant string `json:"grant"` // never logged
}
