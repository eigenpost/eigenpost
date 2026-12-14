// Package dnspub publishes the DNS records the bundled mail server needs
// through a DNS provider's API, and tells which are published, wrong, missing
// or out of the provider's reach. It changes only the records Eigenpost owns;
// nothing else in a zone is ever touched.
package dnspub

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/libdns/cloudflare"
	"github.com/libdns/libdns"

	"github.com/eigenpost/webmail/backend/internal/config"
)

// Provider is a DNS provider's zones and records, as libdns gives them.
type Provider interface {
	libdns.RecordGetter
	libdns.RecordAppender
	libdns.RecordDeleter
	libdns.ZoneLister
}

// ErrNoProvider means no DNS provider is connected.
var ErrNoProvider = errors.New("dnspub: no DNS provider connected")

// New is the provider named, reached with token through client.
func New(provider, token string, client *http.Client) (Provider, error) {
	if provider != config.DNSCloudflare {
		return nil, fmt.Errorf("dnspub: unknown provider %q", provider)
	}
	return &cloudflare.Provider{APIToken: token, HTTPClient: client}, nil
}

// Zones lists the zones p reaches, in lower case without the final dot.
// shortcut: libdns/cloudflare lists one page (20 zones); a token reaching more
// misses some until the library pages.
func Zones(ctx context.Context, p Provider) ([]string, error) {
	list, err := p.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(list))
	for _, z := range list {
		out = append(out, normalName(z.Name))
	}
	return out, nil
}

// ZoneFor is the zone among zones that holds name: the longest that is name
// or a parent of it, "" for none.
func ZoneFor(name string, zones []string) string {
	name = normalName(name)
	best := ""
	for _, z := range zones {
		z = normalName(z)
		if (name == z || strings.HasSuffix(name, "."+z)) && len(z) > len(best) {
			best = z
		}
	}
	return best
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

// zonesHolding are the zones in zones that hold at least one of names.
func zonesHolding(zones, names []string) []string {
	var out []string
	for _, n := range names {
		if z := ZoneFor(n, zones); z != "" && !slices.Contains(out, z) {
			out = append(out, z)
		}
	}
	return out
}
