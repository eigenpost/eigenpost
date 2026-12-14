package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

// DNSTokenCheck checks a DNS provider and its token before they are saved:
// the zones it reaches that hold the server's domains, and what to warn
// about. One that can't be saved is a *dnspub.TokenError.
type DNSTokenCheck func(ctx context.Context, dns config.DNS, token string) (zones, warnings []string, err error)

// publishTimeout bounds publishing after a change: the change is made
// already, and what didn't go out shows in domain health.
const publishTimeout = time.Minute

// putDNS checks the provider with its token, sent or kept, before it is
// saved, then publishes what is missing. A kept token stays only with its
// provider.
func (d SettingsAdmin) putDNS(w http.ResponseWriter, r *http.Request, adminID string, body []byte) {
	var sent struct {
		Provider string            `json:"provider"`
		Fields   map[string]string `json:"fields"`
		Token    *string           `json:"token"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		writeInvalid(w, config.KeyDNS, "not a valid value")
		return
	}
	dns, err := config.NewDNS(sent.Provider, sent.Fields)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	current, err := d.Settings.Get(config.KeyDNS)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	token := ""
	switch {
	case sent.Token != nil:
		token = *sent.Token
	case current.Value.(settings.DNS).Provider == dns.Provider:
		kept, err := d.Settings.DNSToken()
		if err != nil {
			writeInternalError(w, r, err)
			return
		}
		token = kept
	}
	if token == "" {
		writeInvalid(w, "token", "required")
		return
	}
	if d.DNSCheck == nil {
		writeInternalError(w, r, errors.New("api: no DNS token check"))
		return
	}
	zones, warnings, err := d.DNSCheck(r.Context(), dns, token)
	var failed *dnspub.TokenError
	switch {
	case errors.As(err, &failed):
		slog.Default().InfoContext(r.Context(), "admin: a DNS token didn't pass its check", "problem", failed.Problem, "error", err)
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "dns_token_failed", "problem": failed.Problem, "message": dnsTokenMessages[failed.Problem],
		})
		return
	case err != nil:
		writeInternalError(w, r, err)
		return
	}
	kept := map[string]any{"provider": dns.Provider, "fields": dns.Fields, "zones": zones, "warnings": warnings}
	if sent.Token != nil {
		kept["token"] = token
	}
	value, err := json.Marshal(kept)
	if err != nil {
		writeInternalError(w, r, err)
		return
	}
	entry, err := d.Settings.Put(r.Context(), config.KeyDNS, value, adminID)
	if err != nil {
		writeSettingError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "settings."+config.KeyDNS, "")
	publishAll(r, d.Activity, adminID, d.DNS)
	writeJSON(w, http.StatusOK, entry)
}

var dnsTokenMessages = map[string]string{
	dnspub.ProblemToken:       "The DNS provider refused the token.",
	dnspub.ProblemUnreachable: "The DNS provider didn't answer.",
	dnspub.ProblemNoZone:      "The token reaches none of the server's domains.",
}

// publishAll publishes every missing record after a change that needs new
// ones. A failure never fails the change: it is logged, and shows in domain
// health.
func publishAll(r *http.Request, activity ActivityLog, adminID string, pub *dnspub.Publisher) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), publishTimeout)
	defer cancel()
	if !pub.Connected(ctx) {
		return
	}
	groups, err := pub.PublishAll(ctx)
	if err != nil {
		slog.Default().WarnContext(ctx, "admin: publishing the DNS records failed", "error", err)
	}
	for _, g := range groups {
		if g.Err != nil {
			slog.Default().WarnContext(ctx, "admin: publishing a domain's DNS records failed", "domain", g.Name, "error", g.Err)
		}
		if g.Published > 0 {
			audit(r, activity, adminID, "dns.publish", g.Name, "records", g.Published)
		}
	}
}

// writeNoDNSProvider answers a DNS or certificate route with no provider
// connected.
func writeNoDNSProvider(w http.ResponseWriter) {
	writeJSON(w, http.StatusConflict, map[string]any{"error": "no_dns_provider", "message": "No DNS provider is connected."})
}

// writeDNSError answers a failure to read or change a domain's records.
func writeDNSError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, dnspub.ErrNoProvider) {
		writeNoDNSProvider(w)
		return
	}
	writeMailAdminError(w, r, err)
}

// domainDNS answers every record the domain needs and its state in the
// provider's zone.
func (h *mailAdminHandlers) domainDNS(w http.ResponseWriter, r *http.Request, _ string) {
	domain := normalDomain(r.PathValue("domain"))
	if domain == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	status, err := h.DNS.Domain(r.Context(), domain)
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

// dnsZones answers each zone holding a record the server needs and how many,
// the zones zoneFile has files for, with or without a provider.
func (h *mailAdminHandlers) dnsZones(w http.ResponseWriter, r *http.Request, _ string) {
	zones, err := h.DNS.Zones(r.Context())
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, zones)
}

// zoneFile answers a zone's records as a BIND zone file, with or without a
// provider.
func (h *mailAdminHandlers) zoneFile(w http.ResponseWriter, r *http.Request, _ string) {
	zone := normalDomain(r.PathValue("zone"))
	if zone == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	files, err := h.DNS.ZoneFiles(r.Context(), time.Now())
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	data, ok := files[zone]
	if !ok {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/dns")
	// Only a zone holding the server's names gets here: no quote is in it.
	w.Header().Set("Content-Disposition", `attachment; filename="`+zone+`.zone"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		logMailError(r, "zone_file_write", err)
	}
}

// fixDNS publishes one record, or every missing and wrong one, deleting
// exactly the wrong values first.
func (h *mailAdminHandlers) fixDNS(w http.ResponseWriter, r *http.Request, adminID string) {
	domain := normalDomain(r.PathValue("domain"))
	if domain == "" {
		writeMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	var body struct {
		Name *string `json:"name"`
		Type *string `json:"type"`
	}
	if r.ContentLength != 0 && !decodeStrictJSON(w, r, &body, invalidRequestBody) {
		return
	}
	if (body.Name == nil) != (body.Type == nil) {
		field := "name"
		if body.Name != nil {
			field = "type"
		}
		writeInvalid(w, field, "Give both name and type, or neither.")
		return
	}
	var name, typ string
	if body.Name != nil {
		name, typ = *body.Name, strings.ToUpper(strings.TrimSpace(*body.Type))
	}
	status, n, err := h.DNS.Fix(r.Context(), domain, name, typ)
	switch {
	case errors.Is(err, dnspub.ErrNotNeeded):
		writeInvalid(w, "name", "The domain doesn't need that record.")
		return
	case err != nil && status.Records == nil:
		writeDNSError(w, r, err)
		return
	case err != nil:
		// What failed stays wrong or missing in the answer.
		slog.Default().WarnContext(r.Context(), "admin: fixing a domain's DNS records failed", "domain", domain, "error", err)
	}
	if n > 0 {
		audit(r, h.Activity, adminID, "dns.fix", domain, "records", n)
	}
	writeJSON(w, http.StatusOK, status)
}

// publishDomain publishes what the domain is missing after a change that
// needs new records. A failure never fails the change: it is logged, and
// shows in domain health.
func (h *mailAdminHandlers) publishDomain(r *http.Request, adminID, domain string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), publishTimeout)
	defer cancel()
	if !h.DNS.Connected(ctx) {
		return
	}
	_, n, err := h.DNS.PublishMissing(ctx, domain)
	if err != nil {
		slog.Default().WarnContext(ctx, "admin: publishing a domain's DNS records failed", "domain", domain, "error", err)
	}
	if n > 0 {
		audit(r, h.Activity, adminID, "dns.publish", domain, "records", n)
	}
}

// deleteDKIMRecord deletes a removed key's TXT record. A failure is logged:
// the key is gone either way, and the record only lingers.
func deleteDKIMRecord(ctx context.Context, pub *dnspub.Publisher, domain, selector string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()
	if err := pub.DeleteDKIM(ctx, domain, selector); err != nil {
		slog.Default().WarnContext(ctx, "admin: deleting a removed DKIM key's record failed", "domain", domain, "selector", selector, "error", err)
	}
}
