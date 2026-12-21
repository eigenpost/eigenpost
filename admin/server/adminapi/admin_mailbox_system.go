package adminapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
)

// sendKeyNameMax is the longest name a send key may have, in characters.
const sendKeyNameMax = 64

// sendSetPasswordLink mails an address outside the mailbox a link to choose
// its password. The administrator never sees or types it.
func (h *mailAdminHandlers) sendSetPasswordLink(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		SendTo string `json:"sendTo"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, address)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	a, err := h.Server.Account(ctx, account)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	if a.System {
		api.WriteJSON(w, http.StatusConflict, map[string]any{"error": "system_mailbox", "message": "A system mailbox has no password to set."})
		return
	}
	mailbox := toMailbox(a)
	sendTo, err := config.NormalizeAddress(body.SendTo)
	if err != nil || ownAddress(a, sendTo) {
		writeInvalidAddress(w)
		return
	}
	err = h.Auth.SendSetPasswordLink(ctx, adminID, mailbox.Address, sendTo)
	switch {
	case errors.Is(err, auth.ErrSystemMailOff):
		api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "unsupported", "message": "Eigenpost can't send mail."})
		return
	case errors.Is(err, auth.ErrInvalidAddress):
		writeInvalidAddress(w)
		return
	case err != nil:
		api.WriteMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.setPasswordLink", mailbox.Address)
	w.WriteHeader(http.StatusAccepted)
}

// ownAddress reports whether address delivers to the account itself, so a
// link sent there would land in the mailbox it opens.
func ownAddress(a mailadmin.MoxAccount, address string) bool {
	for _, own := range a.Addresses {
		if strings.EqualFold(own, address) {
			return true
		}
	}
	return false
}

func writeInvalidAddress(w http.ResponseWriter) {
	api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_address", "message": "Use an address outside this mailbox."})
}

// setMailboxSystem turns a mailbox into one used by software, which refuses
// every sign-in and sends only with send keys, or back.
func (h *mailAdminHandlers) setMailboxSystem(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		System *bool `json:"system"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	if body.System == nil {
		api.WriteInvalid(w, "system", "system is required")
		return
	}
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, address)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	if err := h.Server.SetSystem(ctx, account, *body.System); err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	// Two actions, not one with a flag: the activity log keeps only the action and the address.
	action := "mailbox.system.off"
	if *body.System {
		action = "mailbox.system.on"
	}
	audit(r, h.Activity, adminID, action, address)
	w.WriteHeader(http.StatusNoContent)
}

// sendKeyJSON is a send key as the contract shows it; never the key itself.
func sendKeyJSON(k mailadmin.SendKey) map[string]any {
	var lastUsed any
	if !k.LastUsed.IsZero() {
		lastUsed = k.LastUsed.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"id": strconv.FormatInt(k.ID, 10), "name": k.Name,
		"createdAt": k.Created.UTC().Format(time.RFC3339), "lastUsedAt": lastUsed,
	}
}

func (h *mailAdminHandlers) listSendKeys(w http.ResponseWriter, r *http.Request, _ string) {
	ctx := r.Context()
	account, err := h.accountOf(ctx, r.PathValue("address"))
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	keys, err := h.Server.SendKeys(ctx, account)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		out = append(out, sendKeyJSON(k))
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// validSendKeyName is the mail server's rule for a key's name: 1 to 64
// characters, none of them control characters.
func validSendKeyName(name string) bool {
	return api.ValidKeyName(name, sendKeyNameMax)
}

// createSendKey makes a send key and answers it this once: the mail server
// keeps only its hash, and it is never logged here.
func (h *mailAdminHandlers) createSendKey(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Name string `json:"name"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	name := strings.TrimSpace(body.Name)
	if !validSendKeyName(name) {
		api.WriteInvalid(w, "name", "Enter a name of 1 to 64 characters.")
		return
	}
	ctx := r.Context()
	address := strings.ToLower(r.PathValue("address"))
	account, err := h.accountOf(ctx, address)
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	key, info, err := h.Server.CreateSendKey(ctx, account, name)
	if err != nil {
		api.WriteMailServerRefusal(w, r, "name", err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.sendKey.add", address, "name", info.Name)
	out := sendKeyJSON(info)
	out["key"] = key
	api.WriteJSON(w, http.StatusCreated, out)
}

func (h *mailAdminHandlers) removeSendKey(w http.ResponseWriter, r *http.Request, adminID string) {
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
	if err := h.Server.RemoveSendKey(ctx, account, id); err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "mailbox.sendKey.remove", address, "id", id)
	w.WriteHeader(http.StatusNoContent)
}
