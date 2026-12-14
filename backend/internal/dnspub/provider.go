// Package dnspub publishes the DNS records the bundled mail server needs
// through a DNS provider's API, and tells which are published, wrong, missing
// or out of the provider's reach. It changes only the records Eigenpost owns;
// nothing else in a zone is ever touched.
package dnspub

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/libdns/cloudflare"
	"github.com/libdns/desec"
	"github.com/libdns/hetzner/v2"
	"github.com/libdns/libdns"
	"github.com/libdns/rfc2136"
	"github.com/libdns/route53"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// Provider is a DNS provider's records, as libdns gives them, and the zone
// that holds a name.
type Provider interface {
	libdns.RecordGetter
	libdns.RecordAppender
	libdns.RecordDeleter
	// Zone is the zone that holds name, "" when the token reaches none.
	Zone(ctx context.Context, name string) (string, error)
}

// ErrNoProvider means no DNS provider is connected.
var ErrNoProvider = errors.New("dnspub: no DNS provider connected")

// New is the provider d names, reached with token, its one secret. Only
// Cloudflare and DigitalOcean go through client: the other modules take
// none.
func New(d config.DNS, token string, client *http.Client) (Provider, error) {
	if token == "" {
		return nil, fmt.Errorf("dnspub: no token for %s", d.Provider)
	}
	f := d.Fields
	switch d.Provider {
	case config.DNSCloudflare:
		return &cloudflareProvider{
			Provider: &cloudflare.Provider{APIToken: token, HTTPClient: client},
			cf:       cfClient{token: token, client: client},
		}, nil
	case config.DNSHetzner:
		return newSOAProvider(hetzner.New(token), ""), nil
	case config.DNSRoute53:
		return newSOAProvider(&route53Provider{Provider: &route53.Provider{AccessKeyId: f["accessKeyId"], SecretAccessKey: token, Region: f["region"]}}, ""), nil
	case config.DNSDigitalOcean:
		p, err := newDigitalOcean(token, client)
		if err != nil {
			return nil, err
		}
		return newSOAProvider(p, ""), nil
	case config.DNSDeSEC:
		return newSOAProvider(&desec.Provider{Token: token}, ""), nil
	case config.DNSRFC2136:
		p := &rfc2136.Provider{Server: f["server"], KeyName: f["keyName"], KeyAlg: f["keyAlgorithm"], Key: token}
		return newSOAProvider(p, p.Server), nil
	}
	return nil, fmt.Errorf("dnspub: unknown provider %q", d.Provider)
}

// cloudflareProvider lists the token's zones once and keeps them for its
// life: one request or one order.
type cloudflareProvider struct {
	*cloudflare.Provider
	cf    cfClient
	mu    sync.Mutex
	zones []cfZone // nil until listed
}

func (p *cloudflareProvider) Zone(ctx context.Context, name string) (string, error) {
	z, err := p.zoneOf(ctx, name)
	return z.Name, err
}

// zoneOf is the zone that holds name, its zero value for none.
func (p *cloudflareProvider) zoneOf(ctx context.Context, name string) (cfZone, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.zones == nil {
		zones, err := p.cf.zones(ctx)
		if err != nil {
			return cfZone{}, err
		}
		p.zones = append([]cfZone{}, zones...)
	}
	return zoneIn(p.zones, name), nil
}

// AppendRecords adds TLSA records as Cloudflare takes them, in data fields
// libdns/cloudflare doesn't fill, and the rest through libdns.
func (p *cloudflareProvider) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	var done, rest []libdns.Record
	for _, rec := range recs {
		rr := rec.RR()
		if rr.Type != "TLSA" {
			rest = append(rest, rec)
			continue
		}
		data, err := tlsaData(rr.Data)
		if err != nil {
			return done, err
		}
		z, err := p.zoneOf(ctx, zone)
		if err != nil {
			return done, err
		}
		in := map[string]any{"type": "TLSA", "name": libdns.AbsoluteName(rr.Name, zone), "ttl": 1, "data": data}
		if _, err := p.cf.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(z.ID)+"/dns_records", in, nil); err != nil {
			return done, err
		}
		done = append(done, rec)
	}
	if len(rest) == 0 {
		return done, nil
	}
	more, err := p.Provider.AppendRecords(ctx, zone, rest)
	return append(done, more...), err
}

// DeleteRecords deletes TLSA records by their parsed value, as Cloudflare
// may format the content otherwise, and the rest through libdns.
func (p *cloudflareProvider) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	var done, rest []libdns.Record
	for _, rec := range recs {
		rr := rec.RR()
		if rr.Type != "TLSA" {
			rest = append(rest, rec)
			continue
		}
		z, err := p.zoneOf(ctx, zone)
		if err != nil {
			return done, err
		}
		path := "/zones/" + url.PathEscape(z.ID) + "/dns_records"
		var found []struct {
			ID      string `json:"id"`
			Content string `json:"content"`
		}
		q := url.Values{"type": {"TLSA"}, "name": {strings.TrimSuffix(libdns.AbsoluteName(rr.Name, zone), ".")}, "per_page": {"100"}}
		if _, err := p.cf.get(ctx, path+"?"+q.Encode(), &found); err != nil {
			return done, err
		}
		for _, f := range found {
			if normalValue("TLSA", f.Content) != normalValue("TLSA", rr.Data) {
				continue
			}
			if _, err := p.cf.do(ctx, http.MethodDelete, path+"/"+url.PathEscape(f.ID), nil, nil); err != nil {
				return done, err
			}
		}
		done = append(done, rec)
	}
	if len(rest) == 0 {
		return done, nil
	}
	more, err := p.Provider.DeleteRecords(ctx, zone, rest)
	return append(done, more...), err
}

// tlsaData is a TLSA value, "usage selector matching-type hex", as
// Cloudflare's data fields.
func tlsaData(value string) (map[string]any, error) {
	f := strings.Fields(value)
	if len(f) != 4 {
		return nil, fmt.Errorf("dnspub: TLSA %q: want four fields", value)
	}
	var n [3]uint8
	for i := range n {
		v, err := strconv.ParseUint(f[i], 10, 8)
		if err != nil {
			return nil, fmt.Errorf("dnspub: TLSA %q: %w", value, err)
		}
		n[i] = uint8(v)
	}
	if _, err := hex.DecodeString(f[3]); err != nil {
		return nil, fmt.Errorf("dnspub: TLSA %q: %w", value, err)
	}
	return map[string]any{"usage": n[0], "selector": n[1], "matching_type": n[2], "certificate": strings.ToLower(f[3])}, nil
}

// normalName is a DNS name in lower case, without surrounding space or the
// final dot.
func normalName(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

// under reports whether name is domain or below it.
func under(name, domain string) bool {
	return name == domain || strings.HasSuffix(name, "."+domain)
}
