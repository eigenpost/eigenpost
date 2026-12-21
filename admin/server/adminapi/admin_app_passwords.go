package adminapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
)

// listAppPasswords lists a mailbox's app passwords. An administrator never
// makes one: only the person does, for their own devices.
func (h *mailAdminHandlers) listAppPasswords(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	account, err := h.accountOf(ctx, r.PathValue("address"))
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	list, err := h.Server.AppPasswords(ctx, account)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, p := range list {
		out = append(out, api.AppPasswordJSON(p.ID, p.Name, p.Scope, p.Created, p.LastUsed, p.LastAddress))
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// removeAppPassword removes one of a mailbox's app passwords; the device
// using it is refused from then on.
func (h *mailAdminHandlers) removeAppPassword(w http.ResponseWriter, r *http.Request, adminID string) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		api.WriteMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, address)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	if err := h.Server.RemoveAppPassword(ctx, account, id); err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.appPassword.remove", address, "id", id)
	w.WriteHeader(http.StatusNoContent)
}
