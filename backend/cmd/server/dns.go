package main

import (
	"context"
	"net/http"
	"time"

	"github.com/eigenpost/webmail/backend/internal/api"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

// dnsClient reaches the DNS provider's API. Extra certificate authorities,
// as in a test, come through SSL_CERT_FILE.
var dnsClient = &http.Client{Timeout: 30 * time.Second}

// dnsPublisher publishes the bundled server's records through the DNS
// provider in force, its token read at each use; nil without a bundled
// server.
func dnsPublisher(cfg *config.Config, store *settings.Store, server *mailadmin.Mox, addresses func(ctx context.Context) publicaddr.Addresses) *dnspub.Publisher {
	if server == nil {
		return nil
	}
	return &dnspub.Publisher{
		Connect: func(context.Context) (dnspub.Provider, error) {
			provider := cfg.DNSProvider()
			if provider == "" {
				return nil, nil
			}
			token, err := store.DNSToken()
			if err != nil {
				return nil, err
			}
			return dnspub.New(provider, token, dnsClient)
		},
		Server:    server,
		Addresses: addresses,
	}
}

// dnsTokenCheck checks a token against the bundled server's domains; nil
// without one.
func dnsTokenCheck(server *mailadmin.Mox) api.DNSTokenCheck {
	if server == nil {
		return nil
	}
	return func(ctx context.Context, provider, token string) ([]string, []string, error) {
		domains, err := server.Domains(ctx)
		if err != nil {
			return nil, nil, err
		}
		names := make([]string, 0, len(domains))
		for _, d := range domains {
			names = append(names, d.Name)
		}
		return dnspub.CheckToken(ctx, provider, token, dnsClient, names)
	}
}
