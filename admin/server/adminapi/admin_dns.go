package adminapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/dnspub"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/settings"
)

// DNSTokenCheck checks a DNS provider and its token before they are saved:
// what it reaches of the server's domains, and what to warn about. One that
// can't be saved is a *dnspub.TokenError.
type DNSTokenCheck func(ctx context.Context, dns config.DNS, token string) (dnspub.Reach, error)

// DNSWriteCheck adds and deletes a test record in zone through a DNS
// provider: whether Eigenpost may change it.
type DNSWriteCheck func(ctx context.Context, dns config.DNS, token, zone string) error

// publishTimeout bounds publishing after a change: the change is made
// already, and what didn't go out shows in domain health.
const publishTimeout = time.Minute

// sentDNS is a DNS provider as PUT settings/dns and POST dns/check take it.
type sentDNS struct {
	Provider string            `json:"provider"`
	Fields   map[string]string `json:"fields"`
	Token    *string           `json:"token"`
}

// checkSentDNS checks a provider sent with its token, the kept one when
// none is sent and the provider stays the same, and answers what it
// reaches; false once it has answered the request with why not.
func (d SettingsAdmin) checkSentDNS(w http.ResponseWriter, r *http.Request, sent sentDNS) (config.DNS, string, dnspub.Reach, bool) {
	dns, err := config.NewDNS(sent.Provider, sent.Fields)
	if err != nil {
		api.WriteSettingError(w, r, err)
		return config.DNS{}, "", dnspub.Reach{}, false
	}
	current, err := d.Settings.Get(config.KeyDNS)
	if err != nil {
		api.WriteSettingError(w, r, err)
		return config.DNS{}, "", dnspub.Reach{}, false
	}
	token := ""
	switch {
	case sent.Token != nil:
		token = *sent.Token
	case current.Value.(settings.DNS).Provider == dns.Provider:
		kept, err := d.Settings.DNSToken()
		if err != nil {
			api.WriteInternalError(w, r, err)
			return config.DNS{}, "", dnspub.Reach{}, false
		}
		token = kept
	}
	if token == "" {
		api.WriteInvalid(w, "token", "required")
		return config.DNS{}, "", dnspub.Reach{}, false
	}
	if d.DNSCheck == nil {
		api.WriteInternalError(w, r, errors.New("api: no DNS token check"))
		return config.DNS{}, "", dnspub.Reach{}, false
	}
	reach, err := d.DNSCheck(r.Context(), dns, token)
	var failed *dnspub.TokenError
	switch {
	case errors.As(err, &failed):
		slog.Default().InfoContext(r.Context(), "admin: a DNS token didn't pass its check", "problem", failed.Problem, "error", err)
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "dns_token_failed", "problem": failed.Problem, "message": dnsTokenMessages[failed.Problem],
		})
		return config.DNS{}, "", dnspub.Reach{}, false
	case err != nil:
		api.WriteInternalError(w, r, err)
		return config.DNS{}, "", dnspub.Reach{}, false
	}
	return dns, token, reach, true
}

// putDNS checks the provider with its token, sent or kept, before it is
// saved, then publishes what is missing.
func (d SettingsAdmin) putDNS(w http.ResponseWriter, r *http.Request, adminID string, body []byte) {
	var sent sentDNS
	if err := json.Unmarshal(body, &sent); err != nil {
		api.WriteInvalid(w, config.KeyDNS, "not a valid value")
		return
	}
	dns, token, reach, ok := d.checkSentDNS(w, r, sent)
	if !ok {
		return
	}
	zones, warnings := reach.ZoneNames(), reach.Warnings
	kept := map[string]any{"provider": dns.Provider, "fields": dns.Fields, "zones": zones, "warnings": warnings}
	if sent.Token != nil {
		kept["token"] = token
	}
	value, err := json.Marshal(kept)
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	entry, err := d.Settings.Put(r.Context(), config.KeyDNS, value, adminID)
	if err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	audit(r, d.Activity, adminID, "settings."+config.KeyDNS, "")
	publishAll(r, d.Activity, adminID, d.DNS)
	api.WriteJSON(w, http.StatusOK, entry)
}

// checkDNS checks a provider as putDNS does, and whether it may change the
// first zone it reaches, saving nothing.
func (d SettingsAdmin) checkDNS(w http.ResponseWriter, r *http.Request, _ string) {
	if _, err := d.Settings.Get(config.KeyDNS); err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	// Read as PUT settings/dns reads it, so the value read can be sent back.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, api.MaxJSONBodyBytes))
	var sent sentDNS
	if err == nil {
		err = json.Unmarshal(body, &sent)
	}
	if err != nil {
		api.WriteInvalid(w, config.KeyDNS, "not a valid value")
		return
	}
	dns, token, reach, ok := d.checkSentDNS(w, r, sent)
	if !ok {
		return
	}
	if d.DNSWrite == nil {
		api.WriteInternalError(w, r, errors.New("api: no DNS write check"))
		return
	}
	out := map[string]any{"zones": reach.Zones, "missing": reach.Missing, "warnings": reach.Warnings, "canWrite": true}
	if err := d.DNSWrite(r.Context(), dns, token, reach.Zones[0].Zone); err != nil {
		slog.Default().InfoContext(r.Context(), "admin: a DNS provider didn't take a test record", "zone", reach.Zones[0].Zone, "error", err)
		out["canWrite"] = false
		// A plain line of our own: the provider's error may hold more than it should.
		out["writeProblem"] = "The DNS provider didn't let Eigenpost add and delete a test record in " + reach.Zones[0].Zone + "."
	}
	api.WriteJSON(w, http.StatusOK, out)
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
	api.WriteJSON(w, http.StatusConflict, map[string]any{"error": "no_dns_provider", "message": "No DNS provider is connected."})
}

// writeDNSError answers a failure to read or change a domain's records.
func writeDNSError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, dnspub.ErrNoProvider) {
		writeNoDNSProvider(w)
		return
	}
	api.WriteMailAdminError(w, r, err)
}

// domainDNS answers every record the domain needs and its state in the
// provider's zone.
func (h *mailAdminHandlers) domainDNS(w http.ResponseWriter, r *http.Request, _ string) {
	domain := api.NormalDomain(r.PathValue("domain"))
	if domain == "" {
		api.WriteMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	status, err := h.DNS.Domain(r.Context(), domain)
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, status)
}

// dnsSummary answers the provider in force, each zone with how many of its
// records a plain lookup finds in place, and the certificates ordered by DNS
// proof, with or without a provider.
func (h *mailAdminHandlers) dnsSummary(w http.ResponseWriter, r *http.Request, _ string) {
	zones, err := h.DNS.ZoneStates(r.Context())
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	provider := ""
	if h.DNSProvider != nil {
		provider = h.DNSProvider()
	}
	type certificates struct {
		Count      int     `json:"count"`
		NextExpiry *string `json:"nextExpiry"`
	}
	certs := certificates{}
	if h.Certificates.Connected(r.Context()) {
		list, err := h.Certificates.List(r.Context())
		if err != nil {
			api.WriteMailAdminError(w, r, err)
			return
		}
		certs.Count = len(list)
		var next *time.Time
		for _, c := range list {
			if c.NotAfter != nil && (next == nil || c.NotAfter.Before(*next)) {
				next = c.NotAfter
			}
		}
		if next != nil {
			at := next.UTC().Format(time.RFC3339)
			certs.NextExpiry = &at
		}
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"provider": provider, "zones": zones, "certificates": certs})
}

// dnsZones answers each zone holding a record the server needs and how many,
// the zones zoneFile has files for, with or without a provider.
func (h *mailAdminHandlers) dnsZones(w http.ResponseWriter, r *http.Request, _ string) {
	zones, err := h.DNS.Zones(r.Context())
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, zones)
}

// zoneFile answers a zone's records as a BIND zone file, with or without a
// provider.
func (h *mailAdminHandlers) zoneFile(w http.ResponseWriter, r *http.Request, _ string) {
	zone := api.NormalDomain(r.PathValue("zone"))
	if zone == "" {
		api.WriteMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	files, err := h.DNS.ZoneFiles(r.Context(), time.Now())
	if err != nil {
		writeDNSError(w, r, err)
		return
	}
	data, ok := files[zone]
	if !ok {
		api.WriteMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/dns")
	// Only a zone holding the server's names gets here: no quote is in it.
	w.Header().Set("Content-Disposition", `attachment; filename="`+zone+`.zone"`)
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		api.LogMailError(r, "zone_file_write", err)
	}
}

// fixDNS publishes one record, or every missing and wrong one, deleting
// exactly the wrong values first.
func (h *mailAdminHandlers) fixDNS(w http.ResponseWriter, r *http.Request, adminID string) {
	domain := api.NormalDomain(r.PathValue("domain"))
	if domain == "" {
		api.WriteMailAdminError(w, r, mailadmin.ErrNotFound)
		return
	}
	var body struct {
		Name *string `json:"name"`
		Type *string `json:"type"`
	}
	if r.ContentLength != 0 && !api.DecodeStrictJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	if (body.Name == nil) != (body.Type == nil) {
		field := "name"
		if body.Name != nil {
			field = "type"
		}
		api.WriteInvalid(w, field, "Give both name and type, or neither.")
		return
	}
	var name, typ string
	if body.Name != nil {
		name, typ = *body.Name, strings.ToUpper(strings.TrimSpace(*body.Type))
	}
	status, n, err := h.DNS.Fix(r.Context(), domain, name, typ)
	switch {
	case errors.Is(err, dnspub.ErrNotNeeded):
		api.WriteInvalid(w, "name", "The domain doesn't need that record.")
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
	api.WriteJSON(w, http.StatusOK, status)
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
