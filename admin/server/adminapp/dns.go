package adminapp

import (
	"context"
	"net/http"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/adminapi"
	"github.com/eigenpost/eigenpost/admin/server/dnspub"
	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/repeat"
	"github.com/eigenpost/eigenpost/core/server/settings"
)

// dnsClient reaches the DNS provider's API. Extra certificate authorities,
// as in a test, come through SSL_CERT_FILE.
var dnsClient = &http.Client{Transport: repeat.Reads(nil), Timeout: 30 * time.Second}

// dnsPublisher publishes the bundled server's records through the DNS
// provider in force, its token read at each use; nil without a bundled
// server.
func dnsPublisher(cfg *config.Config, store *settings.Store, server *mailadmin.Mox, addresses func(ctx context.Context) publicaddr.Addresses) *dnspub.Publisher {
	if server == nil {
		return nil
	}
	return &dnspub.Publisher{
		Connect: func(context.Context) (dnspub.Provider, error) {
			dns := cfg.DNS()
			if dns.Provider == "" {
				return nil, nil
			}
			token, err := store.DNSToken()
			if err != nil {
				return nil, err
			}
			return dnspub.New(dns, token, dnsClient)
		},
		Server:    server,
		Addresses: addresses,
	}
}

// dnsTokenCheck checks a token against the bundled server's domains; nil
// without one.
func dnsTokenCheck(server *mailadmin.Mox) adminapi.DNSTokenCheck {
	if server == nil {
		return nil
	}
	return func(ctx context.Context, dns config.DNS, token string) (dnspub.Reach, error) {
		domains, err := server.Domains(ctx)
		if err != nil {
			return dnspub.Reach{}, err
		}
		names := make([]string, 0, len(domains))
		for _, d := range domains {
			names = append(names, d.Name)
		}
		return dnspub.CheckToken(ctx, dns, token, dnsClient, names)
	}
}

// dnsWriteCheck checks a DNS provider may change a zone; nil without a
// bundled server.
func dnsWriteCheck(server *mailadmin.Mox) adminapi.DNSWriteCheck {
	if server == nil {
		return nil
	}
	return func(ctx context.Context, dns config.DNS, token, zone string) error {
		return dnspub.CheckWrite(ctx, dns, token, dnsClient, zone)
	}
}
