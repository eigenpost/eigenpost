package app

import (
	"context"
	"strings"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
)

const testBundled = `
bundled:
  imap: {host: mox, port: 1143, tls: none}
  smtp: {host: mox, port: 1587, tls: none}
  admin: "http://mox:1080/admin/"
  adminPasswordFile: mox-admin
`

// bundledWith returns the configuration of the operator file yaml and a
// resolver whose bundled server serves example.org.
func bundledWith(t *testing.T, yaml string) (*config.Config, *discovery.Resolver) {
	t.Helper()
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	resolver := discovery.New(cfg, discovery.WithBundledDomains(func(context.Context) ([]string, error) {
		return []string{"example.org"}, nil
	}))
	if err := resolver.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return cfg, resolver
}

func TestInvitationDomainsOfferBundledDomains(t *testing.T) {
	cfg, resolver := bundledWith(t, testBundled)
	if got := InvitationDomains(cfg, resolver)(); len(got) != 1 || got[0] != "example.org" {
		t.Errorf("offered %v, want the bundled example.org", got)
	}
}

// Stored rules decide which bundled domains get invitations.
func TestInvitationDomainsFollowStoredRules(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules []config.AccessRuleInput
		block []string
		want  string
	}{
		{"own off", []config.AccessRuleInput{{Match: "own"}, {Match: "*", SignIn: true}}, nil, ""},
		// As at sign-in, a refusal wins between rules as specific.
		{"own off, the domain on", []config.AccessRuleInput{{Match: "own"}, {Match: "example.org", SignIn: true}}, nil, ""},
		{"own off, a mailbox on", []config.AccessRuleInput{{Match: "own"}, {Match: "alice@example.org", SignIn: true}}, nil, "example.org"},
		{"own on, the domain off", []config.AccessRuleInput{{Match: "own", SignIn: true}, {Match: "example.org"}}, nil, ""},
		{"own on, blocked", []config.AccessRuleInput{{Match: "own", SignIn: true}}, []string{"example.org"}, ""},
		{"own on", []config.AccessRuleInput{{Match: "own", SignIn: true}, {Match: "*"}}, nil, "example.org"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, resolver := bundledWith(t, testBundled)
			rules, err := config.NewAccessRules(tc.rules, true)
			if err != nil {
				t.Fatal(err)
			}
			blocklist, err := config.NewAccessBlocklist(tc.block)
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.Apply(config.Overrides{Access: &rules, AccessBlocklist: blocklist}); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(InvitationDomains(cfg, resolver)(), ","); got != tc.want {
				t.Errorf("offered %q, want %q", got, tc.want)
			}
		})
	}
}

// A servers entry, in the file or set in the admin app, sends a domain away
// from the bundled server, unless it names the bundled server itself; the
// default server doesn't.
func TestRoutedElsewhere(t *testing.T) {
	cfg, err := config.Parse([]byte(`
servers:
  - domains: [example.com]
    imap: {host: old.example.net, port: 993, tls: tls}
    smtp: {host: old.example.net, port: 465, tls: tls}
  - domains: [example.org]
    imap: {host: MOX., port: 1143, tls: none}
    smtp: {host: mox, port: 1587, tls: none}
default:
  imap: {host: any.example.net, port: 993, tls: tls}
  smtp: {host: any.example.net, port: 465, tls: tls}
` + testBundled))
	if err != nil {
		t.Fatal(err)
	}
	moved := config.Server{
		IMAP: config.Endpoint{Host: "partner.example.net", Port: 993, TLS: "tls"},
		SMTP: config.Endpoint{Host: "partner.example.net", Port: 465, TLS: "tls"},
	}
	if err := cfg.Apply(config.Overrides{MailServers: &config.MailServers{Domains: []config.DomainServer{{Domain: "example.info", Server: moved}}}}); err != nil {
		t.Fatal(err)
	}
	elsewhere := RoutedElsewhere(cfg)
	for domain, want := range map[string]bool{
		"example.com":  true,  // the file's entry
		"EXAMPLE.com":  true,  // without case
		"example.info": true,  // the admin app's entry
		"example.org":  false, // an entry naming the bundled server
		"example.edu":  false, // only the default
	} {
		if got := elsewhere(domain); got != want {
			t.Errorf("routedElsewhere(%q) = %v, want %v", domain, got, want)
		}
	}
}
