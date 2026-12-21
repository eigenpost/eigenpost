package adminapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/settings"
)

// withoutServerRoutes answer in place of the mail server's routes on an
// install without a bundled server: the domains are then the access
// setting's domain entries, added and removed by hand.
var withoutServerRoutes = map[string]func(*mailAdminHandlers) adminHandlerFunc{
	"GET /api/v1/admin/domains":             func(h *mailAdminHandlers) adminHandlerFunc { return h.listListedDomains },
	"POST /api/v1/admin/domains":            func(h *mailAdminHandlers) adminHandlerFunc { return h.addListedDomain },
	"DELETE /api/v1/admin/domains/{domain}": func(h *mailAdminHandlers) adminHandlerFunc { return h.removeListedDomain },
}

// listedAccess is the access setting in force.
func (h *mailAdminHandlers) listedAccess() (settings.Access, error) {
	e, err := h.Settings.Get(config.KeyAccess)
	if err != nil {
		return settings.Access{}, err
	}
	v, ok := e.Value.(settings.Access)
	if !ok {
		return settings.Access{}, errors.New("adminapi: the access setting has an unexpected value")
	}
	return v, nil
}

// putListedDomains keeps the access setting with domains as its entries;
// a new entry is a map holding only its domain, so it takes what the file
// says for it.
func (h *mailAdminHandlers) putListedDomains(r *http.Request, adminID string, v settings.Access, domains []any) error {
	body, err := json.Marshal(map[string]any{"rules": v.Rules, "blocklist": v.Blocklist, "domains": domains})
	if err != nil {
		return err
	}
	_, err = h.Settings.Put(r.Context(), config.KeyAccess, body, adminID)
	return err
}

func (h *mailAdminHandlers) listListedDomains(w http.ResponseWriter, r *http.Request, _ string) {
	out := []map[string]any{}
	if h.Settings != nil {
		v, err := h.listedAccess()
		if err != nil {
			api.WriteInternalError(w, r, err)
			return
		}
		for _, d := range v.Domains {
			out = append(out, h.domainJSON(d.Domain, 0, false, ""))
		}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

func (h *mailAdminHandlers) addListedDomain(w http.ResponseWriter, r *http.Request, adminID string) {
	var body struct {
		Domain string `json:"domain"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	domain := api.NormalDomain(body.Domain)
	if !validDomain(domain) {
		api.WriteInvalid(w, "domain", "Enter a domain such as example.com.")
		return
	}
	if h.Settings == nil {
		api.WriteSettingError(w, r, settings.ErrNoDatabase)
		return
	}
	v, err := h.listedAccess()
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	if slices.ContainsFunc(v.Domains, func(d settings.AccessDomain) bool { return d.Domain == domain }) {
		api.WriteInvalid(w, "domain", "That domain is already listed.")
		return
	}
	domains := make([]any, 0, len(v.Domains)+1)
	for _, d := range v.Domains {
		domains = append(domains, d)
	}
	if err := h.putListedDomains(r, adminID, v, append(domains, map[string]string{"domain": domain})); err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "domain.add", domain)
	out := h.domainJSON(domain, 0, false, "")
	out["routedElsewhere"] = false
	api.WriteJSON(w, http.StatusCreated, out)
}

func (h *mailAdminHandlers) removeListedDomain(w http.ResponseWriter, r *http.Request, adminID string) {
	domain := api.NormalDomain(r.PathValue("domain"))
	if h.Settings == nil {
		api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such domain"})
		return
	}
	v, err := h.listedAccess()
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	domains := make([]any, 0, len(v.Domains))
	for _, d := range v.Domains {
		if d.Domain != domain {
			domains = append(domains, d)
		}
	}
	if len(domains) == len(v.Domains) {
		api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "no such domain"})
		return
	}
	if err := h.putListedDomains(r, adminID, v, domains); err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "domain.remove", domain)
	w.WriteHeader(http.StatusNoContent)
}
