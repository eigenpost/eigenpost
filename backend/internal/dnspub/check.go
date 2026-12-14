package dnspub

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/libdns/libdns"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// What a token check finds wrong, as the API names it.
const (
	ProblemToken       = "token"
	ProblemUnreachable = "unreachable"
	ProblemNoZone      = "no_zone"
)

// What a token check warns about, as the API names it: never refused.
const (
	WarnMoreZones   = "more_zones"
	WarnMoreThanDNS = "more_than_dns"
)

// TokenError is a token that can't be saved, and why.
type TokenError struct {
	Problem string
	Err     error
}

func (e *TokenError) Error() string {
	if e.Err == nil {
		return "dnspub: token check: " + e.Problem
	}
	return "dnspub: token check: " + e.Problem + ": " + e.Err.Error()
}

func (e *TokenError) Unwrap() error { return e.Err }

// cloudflareAPI is Cloudflare's API, where libdns/cloudflare goes too.
const cloudflareAPI = "https://api.cloudflare.com/client/v4"

// Reach is what a provider reaches of the server's domains: the zones
// holding them, sorted, each with its domains; the domains in no zone it
// reaches; and what to warn about.
type Reach struct {
	Zones    []ZoneDomains `json:"zones"`
	Missing  []string      `json:"missing"`
	Warnings []string      `json:"warnings"`
}

// ZoneDomains is a zone and the server's domains in it.
type ZoneDomains struct {
	Zone    string   `json:"zone"`
	Domains []string `json:"domains"`
}

// ZoneNames are the zones r reaches.
func (r Reach) ZoneNames() []string {
	out := make([]string, 0, len(r.Zones))
	for _, z := range r.Zones {
		out = append(out, z.Zone)
	}
	return out
}

// reachOf is Reach from each of domains' zone, "" for none it reaches.
func reachOf(domains []string, zoneOf map[string]string, warnings []string) Reach {
	r := Reach{Zones: []ZoneDomains{}, Missing: []string{}, Warnings: warnings}
	for _, d := range domains {
		z := zoneOf[d]
		if z == "" {
			r.Missing = append(r.Missing, d)
			continue
		}
		i := slices.IndexFunc(r.Zones, func(x ZoneDomains) bool { return x.Zone == z })
		if i < 0 {
			r.Zones = append(r.Zones, ZoneDomains{Zone: z})
			i = len(r.Zones) - 1
		}
		r.Zones[i].Domains = append(r.Zones[i].Domains, d)
	}
	slices.SortFunc(r.Zones, func(a, b ZoneDomains) int { return strings.Compare(a.Zone, b.Zone) })
	return r
}

// CheckToken checks a provider before it is saved: that it takes the token,
// and that it reaches the zone of at least one of domains. It answers what
// it reaches, and what to warn about: zones holding none of domains, where
// the provider lists its zones, and a Cloudflare token that can change more
// than DNS. A provider that can't be saved is a *TokenError.
func CheckToken(ctx context.Context, d config.DNS, token string, client *http.Client, domains []string) (Reach, error) {
	names := make([]string, 0, len(domains))
	for _, d := range domains {
		names = append(names, normalName(d))
	}
	var zoneOf map[string]string
	var warnings []string
	var err error
	if d.Provider == config.DNSCloudflare {
		zoneOf, warnings, err = checkCloudflare(ctx, token, client, names)
	} else {
		var prov Provider
		if prov, err = New(d, token, client); err != nil {
			return Reach{}, err
		}
		zoneOf, warnings, err = checkSOA(ctx, prov.(*soaProvider), names)
	}
	if err != nil {
		return Reach{}, err
	}
	return reachOf(names, zoneOf, warnings), nil
}

// checkSOA checks a provider whose zones are found by SOA: one it answers
// for, by reading its records, is one it reaches. It answers each domain's
// zone, "" for none it reaches.
func checkSOA(ctx context.Context, p *soaProvider, domains []string) (map[string]string, []string, error) {
	zoneOf := map[string]string{}
	reached := map[string]bool{}
	var ours []string
	var refused error
	for _, d := range domains {
		zone, err := soaZone(ctx, p.server, d)
		if err != nil {
			return nil, nil, &TokenError{Problem: ProblemUnreachable, Err: err}
		}
		if zone == "" {
			continue
		}
		if ok, seen := reached[zone]; seen {
			if ok {
				zoneOf[d] = zone
			}
			continue
		}
		_, err = p.GetRecords(ctx, zone)
		switch {
		case err != nil && unreachable(err):
			return nil, nil, &TokenError{Problem: ProblemUnreachable, Err: err}
		case err != nil:
			refused = cmp.Or(refused, err)
		default:
			ours = append(ours, zone)
			zoneOf[d] = zone
		}
		reached[zone] = err == nil
	}
	switch {
	case len(ours) == 0 && refused != nil:
		return nil, nil, &TokenError{Problem: ProblemToken, Err: refused}
	case len(ours) == 0:
		return nil, nil, &TokenError{Problem: ProblemNoZone}
	}
	warnings := []string{}
	if lister, ok := p.rec.(libdns.ZoneLister); ok {
		all, err := lister.ListZones(ctx)
		if err != nil {
			problem := ProblemToken
			if unreachable(err) {
				problem = ProblemUnreachable
			}
			return nil, nil, &TokenError{Problem: problem, Err: err}
		}
		if slices.ContainsFunc(all, func(z libdns.Zone) bool { return !slices.Contains(ours, normalName(z.Name)) }) {
			warnings = append(warnings, WarnMoreZones)
		}
	}
	return zoneOf, warnings, nil
}

// checkCloudflare is CheckToken for Cloudflare, which also tells a token
// that can change more than DNS.
func checkCloudflare(ctx context.Context, token string, client *http.Client, domains []string) (map[string]string, []string, error) {
	cf := cfClient{token: token, client: client}
	var verified struct {
		Status string `json:"status"`
	}
	if _, err := cf.get(ctx, "/user/tokens/verify", &verified); err != nil {
		return nil, nil, err
	}
	if verified.Status != "active" {
		return nil, nil, &TokenError{Problem: ProblemToken, Err: fmt.Errorf("token is %q", verified.Status)}
	}
	zones, err := cf.zones(ctx)
	if err != nil {
		return nil, nil, err
	}
	zoneOf := map[string]string{}
	var ours []string
	var first cfZone
	for _, d := range domains {
		z := zoneIn(zones, d)
		zoneOf[d] = z.Name
		if z.Name != "" && !slices.Contains(ours, z.Name) {
			if len(ours) == 0 {
				first = z
			}
			ours = append(ours, z.Name)
		}
	}
	if len(ours) == 0 {
		return nil, nil, &TokenError{Problem: ProblemNoZone}
	}
	warnings := []string{}
	if len(zones) > len(ours) {
		warnings = append(warnings, WarnMoreZones)
	}
	// A token limited to DNS can't read a zone's settings.
	var settings json.RawMessage
	if _, err := cf.get(ctx, "/zones/"+url.PathEscape(first.ID)+"/settings", &settings); err == nil {
		warnings = append(warnings, WarnMoreThanDNS)
	} else if te := (*TokenError)(nil); !errors.As(err, &te) || te.Problem != ProblemToken {
		// Refused is the answer hoped for; anything else is no answer.
		return nil, nil, err
	}
	return zoneOf, warnings, nil
}

// cfClient calls Cloudflare's API beyond what libdns covers.
type cfClient struct {
	token  string
	client *http.Client
}

// cfResultInfo is how many a listing holds in all.
type cfResultInfo struct {
	TotalCount int `json:"total_count"`
}

// cfZone is a zone as Cloudflare lists it.
type cfZone struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// zonesPerPage is the most zones Cloudflare lists on one page.
const zonesPerPage = 50

// zones lists every zone the token reaches, a page at a time: one request
// for most, where asking zone by zone took one for each name and parent.
func (c cfClient) zones(ctx context.Context) ([]cfZone, error) {
	var all []cfZone
	for page := 1; ; page++ {
		var some []cfZone
		info, err := c.get(ctx, "/zones?"+url.Values{"per_page": {strconv.Itoa(zonesPerPage)}, "page": {strconv.Itoa(page)}}.Encode(), &some)
		if err != nil {
			return nil, err
		}
		for _, z := range some {
			all = append(all, cfZone{ID: z.ID, Name: normalName(z.Name)})
		}
		if len(some) == 0 || len(all) >= info.TotalCount {
			return all, nil
		}
	}
}

// zoneIn is the zone of zones that holds name, the longest, or the zero
// value for none.
func zoneIn(zones []cfZone, name string) cfZone {
	name = normalName(name)
	var best cfZone
	for _, z := range zones {
		if under(name, z.Name) && len(z.Name) > len(best.Name) {
			best = z
		}
	}
	return best
}

// get calls path and decodes the answer's result into out. A refusal (401,
// 403 or success false) is a *TokenError with ProblemToken; no answer, or a
// server error, ProblemUnreachable.
func (c cfClient) get(ctx context.Context, path string, out any) (cfResultInfo, error) {
	return c.do(ctx, http.MethodGet, path, nil, out)
}

// do is get with any method, and in, when not nil, sent as JSON.
func (c cfClient) do(ctx context.Context, method, path string, in, out any) (cfResultInfo, error) {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return cfResultInfo{}, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, cloudflareAPI+path, body)
	if err != nil {
		return cfResultInfo{}, err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return cfResultInfo{}, &TokenError{Problem: ProblemUnreachable, Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return cfResultInfo{}, &TokenError{Problem: ProblemUnreachable, Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	var answer struct {
		Success    bool            `json:"success"`
		Result     json.RawMessage `json:"result"`
		ResultInfo cfResultInfo    `json:"result_info"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20)).Decode(&answer); err != nil {
		return cfResultInfo{}, &TokenError{Problem: ProblemUnreachable, Err: fmt.Errorf("unreadable answer: %w", err)}
	}
	if resp.StatusCode >= 400 || !answer.Success {
		return cfResultInfo{}, &TokenError{Problem: ProblemToken, Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	if out == nil {
		return answer.ResultInfo, nil
	}
	if err := json.Unmarshal(answer.Result, out); err != nil {
		return cfResultInfo{}, &TokenError{Problem: ProblemUnreachable, Err: fmt.Errorf("unreadable result: %w", err)}
	}
	return answer.ResultInfo, nil
}

// checkWriteTimeout bounds deleting the test record once the check is over.
const checkWriteTimeout = 30 * time.Second

// CheckWrite adds a TXT record at _eigenpost-check.<zone> through the
// provider and deletes it again: whether Eigenpost may change the zone.
func CheckWrite(ctx context.Context, d config.DNS, token string, client *http.Client, zone string) error {
	prov, err := New(d, token, client)
	if err != nil {
		return err
	}
	rec := libdns.TXT{Name: "_eigenpost-check", Text: "eigenpost-check-" + rand.Text()}
	_, addErr := prov.AppendRecords(ctx, normalName(zone), []libdns.Record{rec})
	// Deleted even when adding failed: it may have been added all the same.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkWriteTimeout)
	defer cancel()
	_, delErr := prov.DeleteRecords(cleanup, normalName(zone), []libdns.Record{rec})
	return errors.Join(addErr, delErr)
}
