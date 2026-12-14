package dnspub

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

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

// CheckToken checks a provider before it is saved: that it takes the token,
// and that it reaches the zone of at least one of domains. It answers the
// zones it reaches that hold one of domains, sorted, and what to warn about:
// zones holding none of domains, where the provider lists its zones, and a
// Cloudflare token that can change more than DNS. A provider that can't be
// saved is a *TokenError.
func CheckToken(ctx context.Context, d config.DNS, token string, client *http.Client, domains []string) (zones, warnings []string, err error) {
	if d.Provider == config.DNSCloudflare {
		return checkCloudflare(ctx, token, client, domains)
	}
	prov, err := New(d, token, client)
	if err != nil {
		return nil, nil, err
	}
	return checkSOA(ctx, prov.(*soaProvider), domains)
}

// checkSOA checks a provider whose zones are found by SOA: one it answers
// for, by reading its records, is one it reaches.
func checkSOA(ctx context.Context, p *soaProvider, domains []string) (zones, warnings []string, err error) {
	var ours []string
	var refused error
	for _, d := range domains {
		zone, err := soaZone(ctx, p.server, d)
		if err != nil {
			return nil, nil, &TokenError{Problem: ProblemUnreachable, Err: err}
		}
		if zone == "" || slices.Contains(ours, zone) {
			continue
		}
		if _, err := p.GetRecords(ctx, zone); err != nil {
			if unreachable(err) {
				return nil, nil, &TokenError{Problem: ProblemUnreachable, Err: err}
			}
			refused = cmp.Or(refused, err)
			continue
		}
		ours = append(ours, zone)
	}
	switch {
	case len(ours) == 0 && refused != nil:
		return nil, nil, &TokenError{Problem: ProblemToken, Err: refused}
	case len(ours) == 0:
		return nil, nil, &TokenError{Problem: ProblemNoZone}
	}
	warnings = []string{}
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
	slices.Sort(ours)
	return ours, warnings, nil
}

// checkCloudflare is CheckToken for Cloudflare, which also tells a token
// that can change more than DNS.
func checkCloudflare(ctx context.Context, token string, client *http.Client, domains []string) (zones, warnings []string, err error) {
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
	var ours []string
	var first cfZone
	for _, d := range domains {
		z, err := cf.zoneOf(ctx, normalName(d))
		if err != nil {
			return nil, nil, err
		}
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
	warnings = []string{}
	// One short page: only its total is wanted.
	var some []cfZone
	info, err := cf.get(ctx, "/zones?per_page=5", &some)
	if err != nil {
		return nil, nil, err
	}
	if info.TotalCount > len(ours) {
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
	slices.Sort(ours)
	return ours, warnings, nil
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

// zoneOf is the zone that holds name, its zero value for none: of the
// candidates name and each parent above the top level, the longest the token
// reaches.
func (c cfClient) zoneOf(ctx context.Context, name string) (cfZone, error) {
	labels := strings.Split(name, ".")
	for i := 0; i < len(labels)-1; i++ {
		candidate := strings.Join(labels[i:], ".")
		var found []cfZone
		if _, err := c.get(ctx, "/zones?"+url.Values{"name": {candidate}}.Encode(), &found); err != nil {
			return cfZone{}, err
		}
		if len(found) > 0 {
			return cfZone{ID: found[0].ID, Name: normalName(found[0].Name)}, nil
		}
	}
	return cfZone{}, nil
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
