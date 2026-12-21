package adminapi

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/dnscert"
	"github.com/eigenpost/eigenpost/core/server/api"
)

// maxCertificateNames bounds the names one certificate is ordered for.
const maxCertificateNames = 50

// listCertificates answers the certificates ordered by DNS proof.
func (h *mailAdminHandlers) listCertificates(w http.ResponseWriter, r *http.Request, _ string) {
	if !h.Certificates.Connected(r.Context()) {
		writeNoDNSProvider(w)
		return
	}
	list, err := h.Certificates.List(r.Context())
	if err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	type certificate struct {
		Names     []string `json:"names"`
		NotAfter  *string  `json:"notAfter"`
		LastError *string  `json:"lastError"`
	}
	out := make([]certificate, 0, len(list))
	for _, c := range list {
		item := certificate{Names: c.Names}
		if c.NotAfter != nil {
			at := c.NotAfter.UTC().Format(time.RFC3339)
			item.NotAfter = &at
		}
		if c.LastError != "" {
			item.LastError = &c.LastError
		}
		out = append(out, item)
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// certificateName is a name as a certificate takes it, lower case: a host,
// or a wildcard one label deep over one; "" for anything else.
func certificateName(name string) string {
	name = api.NormalDomain(name)
	if validDomain(strings.TrimPrefix(name, "*.")) {
		return name
	}
	return ""
}

// addCertificate orders a certificate for names in the background.
func (h *mailAdminHandlers) addCertificate(w http.ResponseWriter, r *http.Request, adminID string) {
	if !h.Certificates.Connected(r.Context()) {
		writeNoDNSProvider(w)
		return
	}
	var body struct {
		Names []string `json:"names"`
	}
	if !api.DecodeStrictJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	if len(body.Names) == 0 || len(body.Names) > maxCertificateNames {
		api.WriteInvalid(w, "names", "Name between 1 and 50 hosts.")
		return
	}
	var names []string
	for _, n := range body.Names {
		name := certificateName(n)
		if name == "" {
			api.WriteInvalid(w, "names", n+" isn't a host name or a wildcard such as *.example.com.")
			return
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	var outside *dnscert.NameError
	switch err := h.Certificates.CheckNames(r.Context(), names); {
	case errors.As(err, &outside):
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error": "name_not_in_zone", "field": "names", "message": outside.Name + " is in no zone the DNS token reaches.",
		})
		return
	case errors.Is(err, dnscert.ErrNoProvider):
		writeNoDNSProvider(w)
		return
	case err != nil:
		api.WriteInternalError(w, r, err)
		return
	}
	h.Certificates.Start(names)
	audit(r, h.Activity, adminID, "dns.certificate", names[0], "names", strings.Join(names, ","))
	w.WriteHeader(http.StatusAccepted)
}

// removeCertificate has mox go back to its own certificate for the names of
// the one whose first name is in the path; one that isn't there is no error.
func (h *mailAdminHandlers) removeCertificate(w http.ResponseWriter, r *http.Request, adminID string) {
	if !h.Certificates.Connected(r.Context()) {
		writeNoDNSProvider(w)
		return
	}
	name := api.NormalDomain(r.PathValue("name"))
	if err := h.Certificates.Remove(r.Context(), name); err != nil {
		api.WriteMailAdminError(w, r, err)
		return
	}
	audit(r, h.Activity, adminID, "dns.certificate", name, "removed", true)
	w.WriteHeader(http.StatusNoContent)
}
