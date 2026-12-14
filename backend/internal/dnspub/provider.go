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
	"strings"
	"sync"

	"github.com/libdns/cloudflare"
	"github.com/libdns/libdns"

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

// New is the provider named, reached with token through client.
func New(provider, token string, client *http.Client) (Provider, error) {
	if provider != config.DNSCloudflare {
		return nil, fmt.Errorf("dnspub: unknown provider %q", provider)
	}
	return &cloudflareProvider{
		Provider: &cloudflare.Provider{APIToken: token, HTTPClient: client},
		cf:       cfClient{token: token, client: client},
		zones:    map[string]string{},
	}, nil
}

// cloudflareProvider finds zones by name, never by listing them all, and
// keeps each answer for its life: one request or one order.
type cloudflareProvider struct {
	*cloudflare.Provider
	cf    cfClient
	mu    sync.Mutex
	zones map[string]string // name → its zone, "" for none
}

func (p *cloudflareProvider) Zone(ctx context.Context, name string) (string, error) {
	name = normalName(name)
	p.mu.Lock()
	defer p.mu.Unlock()
	if zone, ok := p.zones[name]; ok {
		return zone, nil
	}
	z, err := p.cf.zoneOf(ctx, name)
	if err != nil {
		return "", err
	}
	p.zones[name] = z.Name
	return z.Name, nil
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
