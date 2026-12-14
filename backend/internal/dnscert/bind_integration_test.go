//go:build integration

package dnscert

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/libdns/libdns"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// resolverAt answers from the DNS server at addr (host:port) alone.
func resolverAt(addr string) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}}
}

// Through rfc2136 against a real BIND: publishing adds what example.test is
// missing, Fix replaces a wrong MX, and a certificate is ordered by a DNS
// proof the CA reads from BIND.
func TestRFC2136AgainstBIND(t *testing.T) {
	server, key, directory, moxHost := os.Getenv("EIGENPOST_TEST_BIND_SERVER"), os.Getenv("EIGENPOST_TEST_BIND_KEY"),
		os.Getenv("EIGENPOST_TEST_BIND_ACME_DIRECTORY"), os.Getenv("EIGENPOST_TEST_ACME_MOX_HOST")
	if server == "" || key == "" || directory == "" || moxHost == "" {
		t.Skip("EIGENPOST_TEST_BIND_SERVER, EIGENPOST_TEST_BIND_KEY, EIGENPOST_TEST_BIND_ACME_DIRECTORY and EIGENPOST_TEST_ACME_MOX_HOST not set")
	}
	ctx := t.Context()
	bind := resolverAt(server)
	d, err := config.NewDNS(config.DNSRFC2136, map[string]string{"server": server, "keyName": "eigenpost"})
	if err != nil {
		t.Fatal(err)
	}
	connect := func(context.Context) (dnspub.Provider, error) { return dnspub.New(d, key, nil) }
	ips, err := net.DefaultResolver.LookupHost(ctx, moxHost)
	if err != nil {
		t.Fatal(err)
	}
	mox, err := mailadmin.NewMox("http://"+net.JoinHostPort(ips[0], "1080")+"/admin/", "moxadmin")
	if err != nil {
		t.Fatal(err)
	}

	reach, err := dnspub.CheckToken(ctx, d, key, nil, []string{"example.test"})
	if err != nil || !slices.Equal(reach.ZoneNames(), []string{"example.test"}) {
		t.Fatalf("check = %+v, %v", reach, err)
	}

	// Publish, then Fix a wrong MX.
	pub := &dnspub.Publisher{Connect: connect, Server: mox, Addresses: func(context.Context) publicaddr.Addresses {
		return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.10")}
	}}
	status, _, err := pub.PublishMissing(ctx, "example.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range status.Records {
		if r.State != dnspub.StatePublished {
			t.Errorf("after publishing: %+v", r)
		}
	}
	if txt, err := bind.LookupTXT(ctx, "_dmarc.example.test"); err != nil || len(txt) != 1 || !strings.HasPrefix(txt[0], "v=DMARC1") {
		t.Errorf("BIND's _dmarc TXT = %v, %v", txt, err)
	}
	prov, err := connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.AppendRecords(ctx, "example.test", []libdns.Record{libdns.MX{Name: "@", Preference: 20, Target: "old.example.net."}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := pub.Fix(ctx, "example.test", "example.test", "MX"); err != nil {
		t.Fatal(err)
	}
	mx, err := bind.LookupMX(ctx, "example.test")
	if err != nil || len(mx) != 1 || mx[0].Host != "mail.example.test." {
		t.Errorf("BIND's MX after the fix = %v, %v", mx, err)
	}

	// A certificate, proved through BIND.
	m := &Manager{
		Directory: directory, Accounts: &memAccounts{}, Keys: adSealer{}, Server: mox, Background: ctx, Connect: connect,
		Propagated: func(ctx context.Context, _, name, value string) (bool, error) {
			txt, err := bind.LookupTXT(ctx, name)
			return slices.Contains(txt, value), err
		},
	}
	if _, err := mox.Certificates(ctx); errors.Is(err, mailadmin.ErrNotSupported) {
		t.Skip("this mox takes no handed-in certificates")
	} else if err != nil {
		t.Fatal(err)
	}
	names := []string{"*.example.test"}
	t.Cleanup(func() {
		if err := m.Remove(context.WithoutCancel(ctx), names[0]); err != nil {
			t.Errorf("removing it from mox: %v", err)
		}
	})
	if err := m.CheckNames(ctx, names); err != nil {
		t.Fatal(err)
	}
	m.Start(names)
	m.Wait()
	list, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].NotAfter == nil || list[0].LastError != "" {
		t.Fatalf("after the order = %+v", list)
	}
	if txt, err := bind.LookupTXT(ctx, "_acme-challenge.example.test"); err == nil || len(txt) != 0 {
		t.Errorf("the proof stayed: %v", txt)
	}
}
