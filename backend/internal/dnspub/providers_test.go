package dnspub

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/libdns/desec"
	"github.com/libdns/digitalocean"
	"github.com/libdns/hetzner/v2"
	"github.com/libdns/libdns"
	"github.com/libdns/rfc2136"
	"github.com/libdns/route53"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// simulated is a provider against its simulated API, holding the zones
// example.com and example.net, and the zone's values of a type at a name.
type simulated struct {
	prov Provider
	at   func(name, typ string) []string
}

// simulatedProviders are the providers whose module can be pointed at a
// simulated API, each set up anew per call. Route 53's SOA comes from a fake
// system resolver, so the tests using them don't run in parallel.
var simulatedProviders = map[string]func(t *testing.T) (simulated, config.DNS){
	config.DNSRFC2136: func(t *testing.T) (simulated, config.DNS) {
		dns := newFakeDNS(t, "example.com", "example.net")
		d := config.DNS{Provider: config.DNSRFC2136, Fields: map[string]string{"server": dns.addr, "keyName": tsigName, "keyAlgorithm": "hmac-sha256"}}
		return simulated{prov: mustNew(t, d, tsigSecret), at: dns.at}, d
	},
	config.DNSRoute53: func(t *testing.T) (simulated, config.DNS) {
		r53 := newFakeRoute53(t, "example.com", "example.net")
		useResolver(t, newFakeDNS(t, "example.com", "example.net"))
		useRoute53(t, r53)
		d := config.DNS{Provider: config.DNSRoute53, Fields: map[string]string{"accessKeyId": r53.KeyID, "region": "us-east-1"}}
		return simulated{prov: mustNew(t, d, "secret"), at: r53.at}, d
	},
}

func mustNew(t *testing.T, d config.DNS, token string) Provider {
	t.Helper()
	p, err := New(d, token, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The contract's ownership vectors hold for records read back from each
// provider; a name in no zone it answers for is the administrator's.
func TestProviderOwnershipVectors(t *testing.T) {
	for name, setUp := range simulatedProviders {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			for _, tc := range ownershipVectors {
				s, _ := setUp(t)
				var seed []libdns.Record
				for _, r := range tc.at {
					rec, err := toZone(r, "example.com")
					if err != nil {
						t.Fatal(err)
					}
					seed = append(seed, rec)
				}
				if _, err := s.prov.AppendRecords(ctx, "example.com", seed); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				list, err := s.prov.GetRecords(ctx, "example.com")
				if err != nil {
					t.Fatal(err)
				}
				var at []Record
				for _, rec := range list {
					at = append(at, fromZone(rec, "example.com"))
				}
				got := StateOf(tc.need, at)
				if got.State != tc.state || !slices.Equal(got.Found, tc.found) {
					t.Errorf("%s: %s %v, want %s %v", tc.name, got.State, got.Found, tc.state, tc.found)
				}
			}
			s, _ := setUp(t)
			for n, want := range map[string]string{"mail.example.com": "example.com", "example.net": "example.net", "www.example.org": ""} {
				if zone, err := s.prov.Zone(ctx, n); err != nil || zone != want {
					t.Errorf("Zone(%s) = %q, %v; want %q", n, zone, err, want)
				}
			}
		})
	}
}

// Publishing through each provider adds what is missing beside others'
// records; Fix replaces exactly the wrong MX.
func TestProviderPublishAndFix(t *testing.T) {
	for name, setUp := range simulatedProviders {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			s, _ := setUp(t)
			fake := moxtest.New(t)
			server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
			if err != nil {
				t.Fatal(err)
			}
			if err := server.DomainAdd(ctx, "example.com", "postmaster@example.com", "postmaster"); err != nil {
				t.Fatal(err)
			}
			p := &Publisher{
				Connect: func(context.Context) (Provider, error) { return s.prov, nil },
				Server:  server,
				Addresses: func(context.Context) publicaddr.Addresses {
					return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.1")}
				},
			}
			seed := []libdns.Record{libdns.TXT{Name: "@", Text: "google-site-verification=x"}, libdns.MX{Name: "@", Preference: 10, Target: "old.example.net."}}
			if _, err := s.prov.AppendRecords(ctx, "example.com", seed); err != nil {
				t.Fatal(err)
			}

			after, n, err := p.PublishMissing(ctx, "example.com")
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 || after.Zone != "example.com" || stateOf(t, after, "_dmarc.example.com", "TXT").State != StatePublished ||
				stateOf(t, after, "example.com", "TXT").State != StatePublished {
				t.Errorf("after publishing %d: %+v", n, after)
			}
			if mx := stateOf(t, after, "example.com", "MX"); mx.State != StateWrong || !slices.Equal(mx.Found, []string{"10 old.example.net."}) {
				t.Errorf("MX = %+v", mx)
			}
			if got := s.at("example.com", "TXT"); len(got) != 2 {
				t.Errorf("TXT at the domain = %v", got)
			}

			fixed, n, err := p.Fix(ctx, "example.com", "example.com", "MX")
			if err != nil || n != 1 {
				t.Fatalf("fix: %d, %v", n, err)
			}
			if got := stateOf(t, fixed, "example.com", "MX"); got.State != StatePublished {
				t.Errorf("MX after the fix = %+v", got)
			}
			if mx := s.at("example.com", "MX"); len(mx) != 1 || !strings.Contains(mx[0], "mail.example.net") {
				t.Errorf("MX records = %v", mx)
			}
			if txt := strings.Join(s.at("example.com", "TXT"), " "); !strings.Contains(txt, "google-site-verification") || !strings.Contains(txt, "v=spf1") {
				t.Errorf("TXT after the fix = %v", txt)
			}
		})
	}
}

// Saving checks the provider: the zones it reaches, a refused secret, and
// none of the server's domains.
func TestProviderCheckToken(t *testing.T) {
	for name, setUp := range simulatedProviders {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			_, d := setUp(t)
			zones, warnings, err := CheckToken(ctx, d, tokenFor(d), nil, []string{"mail.example.com", "example.org"})
			if err != nil || !slices.Equal(zones, []string{"example.com"}) || len(warnings) != 0 {
				t.Errorf("check = %v %v, %v", zones, warnings, err)
			}
			var te *TokenError
			if _, _, err := CheckToken(ctx, d, tokenFor(d), nil, []string{"example.org"}); !errors.As(err, &te) || te.Problem != ProblemNoZone {
				t.Errorf("no zone: %v", err)
			}
			wrong := config.DNS{Provider: d.Provider, Fields: map[string]string{}}
			for k, v := range d.Fields {
				wrong.Fields[k] = v
			}
			token := "d3Jvbmc="
			if d.Provider == config.DNSRoute53 {
				wrong.Fields["accessKeyId"] = "AKIAOTHER0000000"
			}
			if _, _, err := CheckToken(ctx, wrong, token, nil, []string{"example.com"}); !errors.As(err, &te) || te.Problem != ProblemToken {
				t.Errorf("refused: %v", err)
			}
		})
	}
}

func tokenFor(d config.DNS) string {
	if d.Provider == config.DNSRFC2136 {
		return tsigSecret
	}
	return "secret"
}

// rfc2136 asks its own server for zones, so a server that isn't there is
// unreachable.
func TestRFC2136Unreachable(t *testing.T) {
	t.Parallel()
	d := config.DNS{Provider: config.DNSRFC2136, Fields: map[string]string{"server": "127.0.0.1:1", "keyName": tsigName, "keyAlgorithm": "hmac-sha256"}}
	var te *TokenError
	if _, _, err := CheckToken(t.Context(), d, tsigSecret, nil, []string{"example.com"}); !errors.As(err, &te) || te.Problem != ProblemUnreachable {
		t.Errorf("unreachable: %v", err)
	}
}

// Hetzner, DigitalOcean and deSEC are construction and field checks only:
// their modules reach only the real APIs, with no client or address to
// point elsewhere. Each provider gets its fields and secret.
func TestNewProviders(t *testing.T) {
	t.Parallel()
	mk := func(provider string, fields map[string]string) moduleRecords {
		t.Helper()
		d, err := config.NewDNS(provider, fields)
		if err != nil {
			t.Fatal(err)
		}
		p, err := New(d, "tok", nil)
		if err != nil {
			t.Fatal(err)
		}
		return p.(*soaProvider).rec
	}
	if p, ok := mk(config.DNSHetzner, nil).(*hetzner.Provider); !ok || p.APIToken != "tok" {
		t.Errorf("hetzner = %#v", p)
	}
	if p, ok := mk(config.DNSDigitalOcean, nil).(*digitalocean.Provider); !ok || p.APIToken != "tok" {
		t.Errorf("digitalocean = %#v", p)
	}
	if p, ok := mk(config.DNSDeSEC, nil).(*desec.Provider); !ok || p.Token != "tok" {
		t.Errorf("desec = %#v", p)
	}
	if p, ok := mk(config.DNSRoute53, map[string]string{"accessKeyId": "AKIAEXAMPLE00000"}).(*route53.Provider); !ok ||
		p.AccessKeyId != "AKIAEXAMPLE00000" || p.SecretAccessKey != "tok" || p.Region != "us-east-1" {
		t.Errorf("route53 = %#v", p)
	}
	rfc := mk(config.DNSRFC2136, map[string]string{"server": "ns1.example.com:53", "keyName": "k"})
	if p, ok := rfc.(*rfc2136.Provider); !ok || p.Server != "ns1.example.com:53" || p.KeyName != "k" || p.KeyAlg != "hmac-sha256" || p.Key != "tok" {
		t.Errorf("rfc2136 = %#v", p)
	}
	if _, err := New(config.DNS{Provider: config.DNSHetzner}, "", nil); err == nil {
		t.Error("no token was taken")
	}
	if _, err := New(config.DNS{Provider: "other"}, "tok", nil); err == nil {
		t.Error("an unknown provider was taken")
	}
}
