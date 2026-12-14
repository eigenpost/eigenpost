package dnspub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"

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

// CheckToken checks a token before it is saved: that the provider takes it,
// and that it reaches the zone of at least one of domains. It answers the
// zones it reaches that hold one of domains, sorted, and what to warn about: zones holding none of
// domains, and a token that can change more than DNS. A token that can't be
// saved is a *TokenError.
func CheckToken(ctx context.Context, provider, token string, client *http.Client, domains []string) (zones, warnings []string, err error) {
	if provider != config.DNSCloudflare {
		return nil, nil, fmt.Errorf("dnspub: unknown provider %q", provider)
	}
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
	type zone struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var all []zone
	for page := 1; ; page++ {
		var list []zone
		info, err := cf.get(ctx, "/zones?"+url.Values{"per_page": {"50"}, "page": {fmt.Sprint(page)}}.Encode(), &list)
		if err != nil {
			return nil, nil, err
		}
		all = append(all, list...)
		if len(list) == 0 || info.TotalPages <= page {
			break
		}
	}
	zones = make([]string, 0, len(all))
	for _, z := range all {
		zones = append(zones, normalName(z.Name))
	}
	ours := zonesHolding(zones, domains)
	if len(ours) == 0 {
		return nil, nil, &TokenError{Problem: ProblemNoZone}
	}
	warnings = []string{}
	if len(ours) < len(zones) {
		warnings = append(warnings, WarnMoreZones)
	}
	// A token limited to DNS can't read a zone's settings.
	i := slices.IndexFunc(all, func(z zone) bool { return normalName(z.Name) == ours[0] })
	var settings json.RawMessage
	if _, err := cf.get(ctx, "/zones/"+url.PathEscape(all[i].ID)+"/settings", &settings); err == nil {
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

// cfResultInfo is how a listing pages.
type cfResultInfo struct {
	TotalPages int `json:"total_pages"`
}

// get calls path and decodes the answer's result into out. A refusal (401,
// 403 or success false) is a *TokenError with ProblemToken; no answer, or a
// server error, ProblemUnreachable.
func (c cfClient) get(ctx context.Context, path string, out any) (cfResultInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cloudflareAPI+path, nil)
	if err != nil {
		return cfResultInfo{}, err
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
	var body struct {
		Success    bool            `json:"success"`
		Result     json.RawMessage `json:"result"`
		ResultInfo cfResultInfo    `json:"result_info"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20)).Decode(&body); err != nil {
		return cfResultInfo{}, &TokenError{Problem: ProblemUnreachable, Err: fmt.Errorf("unreadable answer: %w", err)}
	}
	if resp.StatusCode >= 400 || !body.Success {
		return cfResultInfo{}, &TokenError{Problem: ProblemToken, Err: fmt.Errorf("HTTP %d", resp.StatusCode)}
	}
	if err := json.Unmarshal(body.Result, out); err != nil {
		return cfResultInfo{}, &TokenError{Problem: ProblemUnreachable, Err: fmt.Errorf("unreadable result: %w", err)}
	}
	return body.ResultInfo, nil
}
