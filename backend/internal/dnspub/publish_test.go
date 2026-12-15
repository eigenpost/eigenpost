package dnspub

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub/cftest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// newPublisher is a publisher for example.com on a fake mox, through a fake
// Cloudflare holding the zones example.com and example.net.
func newPublisher(t *testing.T) (*Publisher, *cftest.Server) {
	t.Helper()
	fake := moxtest.New(t)
	server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.DomainAdd(t.Context(), "example.com", "postmaster@example.com", "postmaster"); err != nil {
		t.Fatal(err)
	}
	cf := cftest.New(t, "example.com", "example.net")
	p := &Publisher{
		Connect: func(context.Context) (Provider, error) {
			return New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
		},
		Server: server,
		Addresses: func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.1")}
		},
	}
	return p, cf
}

func stateOf(t *testing.T, s DomainStatus, name, typ string) Status {
	t.Helper()
	for _, r := range s.Records {
		if r.Name == name && r.Type == typ {
			return r
		}
	}
	t.Fatalf("no %s %s in %+v", typ, name, s.Records)
	return Status{}
}

// Publishing adds what is missing and leaves a wrong MX and others' records
// alone; Fix replaces exactly the wrong one.
func TestPublishAndFix(t *testing.T) {
	t.Parallel()
	p, cf := newPublisher(t)
	ctx := t.Context()
	cf.Add("example.com", cftest.Record{Type: "TXT", Name: "example.com", Content: `"google-site-verification=x"`})
	cf.Add("example.com", cftest.Record{Type: "MX", Name: "example.com", Content: "old.example.net", Priority: 10})

	before, err := p.Domain(ctx, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if before.Zone != "example.com" || stateOf(t, before, "_dmarc.example.com", "TXT").State != StateMissing {
		t.Errorf("before = %+v", before)
	}
	after, n, err := p.PublishMissing(ctx, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 || stateOf(t, after, "example.com", "TXT").State != StatePublished || stateOf(t, after, "_dmarc.example.com", "TXT").State != StatePublished {
		t.Errorf("after publishing %d: %+v", n, after)
	}
	mx := stateOf(t, after, "example.com", "MX")
	if mx.State != StateWrong || len(mx.Found) != 1 || mx.Found[0] != "10 old.example.net." {
		t.Errorf("MX = %+v", mx)
	}
	if len(cf.At("example.com", "TXT")) != 2 {
		t.Errorf("TXT at the domain = %+v", cf.At("example.com", "TXT"))
	}

	if _, _, err := p.Fix(ctx, "example.com", "www.example.com", "A"); !errors.Is(err, ErrNotNeeded) {
		t.Errorf("fixing a record not needed: %v", err)
	}
	fixed, n, err := p.Fix(ctx, "example.com", "example.com", "MX")
	if err != nil || n != 1 {
		t.Fatalf("fix: %d, %v", n, err)
	}
	if got := stateOf(t, fixed, "example.com", "MX"); got.State != StatePublished {
		t.Errorf("MX after the fix = %+v", got)
	}
	if mxs := cf.At("example.com", "MX"); len(mxs) != 1 || mxs[0].Content != "mail.example.net" {
		t.Errorf("MX records = %+v", mxs)
	}
	if got := cf.At("example.com", "TXT"); len(got) != 2 || !strings.Contains(got[0].Content, "google-site-verification") {
		t.Errorf("the other TXT was touched: %+v", got)
	}
}

// Both of the mail host's TLSA records are published beside each other; a
// third is wrong, and Fix deletes only it.
func TestPublishTLSA(t *testing.T) {
	t.Parallel()
	p, cf := newPublisher(t)
	ctx := t.Context()
	const name = "_25._tcp.mail.example.net"
	if _, _, err := p.PublishMissing(ctx, "example.com"); err != nil {
		t.Fatal(err)
	}
	if got := cf.At(name, "TLSA"); len(got) != 2 || got[0].Usage != 3 || got[0].Certificate != strings.Repeat("ab", 32) {
		t.Fatalf("TLSA = %+v", got)
	}
	cf.Add("example.net", cftest.Record{Type: "TLSA", Name: name, Content: "3 1 1 " + strings.Repeat("EF", 32)})
	before, err := p.Domain(ctx, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range before.Records {
		if s.Type == "TLSA" && (s.State != StateWrong || len(s.Found) != 1 || s.Found[0] != "3 1 1 "+strings.Repeat("ef", 32)) {
			t.Errorf("before the fix: %+v", s)
		}
	}
	fixed, n, err := p.Fix(ctx, "example.com", name, "TLSA")
	if err != nil || n == 0 {
		t.Fatalf("fix: %d, %v", n, err)
	}
	for _, s := range fixed.Records {
		if s.Type == "TLSA" && s.State != StatePublished {
			t.Errorf("after the fix: %+v", s)
		}
	}
	if got := cf.At(name, "TLSA"); len(got) != 2 {
		t.Errorf("TLSA after the fix = %+v", got)
	}
}

// Every domain, then the mail host under none of them, which here is in the
// example.net zone.
func TestPublishAll(t *testing.T) {
	t.Parallel()
	p, cf := newPublisher(t)
	groups, err := p.PublishAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 2 || groups[0].Name != "example.com" || groups[0].Err != nil || groups[1].Name != "" || groups[1].Published != 1 {
		t.Errorf("groups = %+v", groups)
	}
	if a := cf.At("mail.example.net", "A"); len(a) != 1 || a[0].Content != "192.0.2.1" {
		t.Errorf("mail host A = %+v", a)
	}
	// Again: nothing left to publish.
	groups, err = p.PublishAll(t.Context())
	if err != nil || groups[0].Published != 0 || groups[1].Published != 0 {
		t.Errorf("second run = %+v, %v", groups, err)
	}
}

// A removed key's TXT goes, others stay; with no provider nothing happens.
func TestDeleteDKIM(t *testing.T) {
	t.Parallel()
	p, cf := newPublisher(t)
	cf.Add("example.com", cftest.Record{Type: "TXT", Name: "2025a._domainkey.example.com", Content: `"v=DKIM1;p=x"`})
	cf.Add("example.com", cftest.Record{Type: "TXT", Name: "2025b._domainkey.example.com", Content: `"v=DKIM1;p=y"`})
	if err := p.DeleteDKIM(t.Context(), "example.com", "2025a"); err != nil {
		t.Fatal(err)
	}
	if len(cf.At("2025a._domainkey.example.com", "")) != 0 || len(cf.At("2025b._domainkey.example.com", "")) != 1 {
		t.Errorf("records = %+v", cf.Records("example.com"))
	}
	none := &Publisher{Connect: func(context.Context) (Provider, error) { return nil, nil }}
	if err := none.DeleteDKIM(t.Context(), "example.com", "2025b"); err != nil {
		t.Errorf("without a provider: %v", err)
	}
	if _, err := none.Domain(t.Context(), "example.com"); !errors.Is(err, ErrNoProvider) {
		t.Errorf("Domain without a provider: %v", err)
	}
}

// A site whose host the operator points elsewhere keeps its addresses: on a
// private network, or at another server by CNAME. A site with none, or
// already this server's, gets this server's, as do the admin app's hosts.
func TestSiteAddresses(t *testing.T) {
	f := newFakeDNS(t, "example.com")
	for _, rr := range []string{
		"vpn.example.com. 300 IN A 10.0.0.1",
		"elsewhere.example.com. 300 IN CNAME host.example.net.",
		"ours.example.com. 300 IN A 192.0.2.1",
		"admin.example.com. 300 IN A 10.0.0.2",
	} {
		f.add("example.com", rr)
	}
	useResolver(t, f)
	fake := moxtest.New(t)
	fake.SetWebserver(`{"WebDNSDomainRedirects":[],"WebDomainRedirects":null,"WebHandlers":[` +
		`{"LogName":"site-vpn.example.com","Domain":"vpn.example.com"},` +
		`{"LogName":"site-elsewhere.example.com","Domain":"elsewhere.example.com"},` +
		`{"LogName":"site-ours.example.com","Domain":"ours.example.com"},` +
		`{"LogName":"site-new.example.com","Domain":"new.example.com"},` +
		`{"LogName":"eigenpost-admin-admin.example.com","Domain":"admin.example.com"}]}`)
	server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	p := &Publisher{
		Server: server,
		Addresses: func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.1")}
		},
	}
	got, err := p.webHosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if want := []string{"admin.example.com", "new.example.com", "ours.example.com"}; !slices.Equal(got, want) {
		t.Errorf("webHosts = %v, want %v", got, want)
	}
}
