package main

import (
	"bytes"
	"context"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/dnspub/cftest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

func testDNSPublisher(t *testing.T, cf *cftest.Server, connected bool) *dnspub.Publisher {
	t.Helper()
	fake := moxtest.New(t)
	server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.DomainAdd(t.Context(), "example.com", "postmaster@example.com", "postmaster"); err != nil {
		t.Fatal(err)
	}
	return &dnspub.Publisher{
		Connect: func(context.Context) (dnspub.Provider, error) {
			if !connected {
				return nil, nil
			}
			return dnspub.New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
		},
		Server: server,
		Addresses: func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.1")}
		},
	}
}

func TestDNSPublishCommand(t *testing.T) {
	t.Parallel()
	cf := cftest.New(t, "example.com", "example.net")
	cf.Add("example.com", cftest.Record{Type: "MX", Name: "example.com", Content: "old.example.net", Priority: 10})
	var out, errs bytes.Buffer
	if code := dnsPublishCommand(t.Context(), testDNSPublisher(t, cf, true), &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	for _, want := range []string{
		"published _dmarc.example.com TXT v=DMARC1;p=reject\n",
		"wrong     example.com MX 10 mail.example.net.  (found: 10 old.example.net.)\n",
		"published mail.example.net A 192.0.2.1\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in\n%s", want, out.String())
		}
	}

	broken := cftest.New(t, "example.com", "example.net")
	broken.RefuseChanges("_dmarc.example.com")
	out.Reset()
	errs.Reset()
	if code := dnsPublishCommand(t.Context(), testDNSPublisher(t, broken, true), &out, &errs); code != 1 || !strings.Contains(errs.String(), "example.com:") {
		t.Errorf("a failure: exit %d, %s", code, errs.String())
	}
	if code := dnsPublishCommand(t.Context(), testDNSPublisher(t, cf, false), &out, &errs); code != 1 {
		t.Errorf("no provider: exit %d", code)
	}
	if code := runDNSCommand([]string{"other"}, &out, &errs); code != 2 {
		t.Errorf("usage: exit %d", code)
	}
}

// Export writes a zone file per zone given, else for each zone the server's
// records are in; a zone holding none of them fails.
func TestDNSExportCommand(t *testing.T) {
	t.Parallel()
	cf := cftest.New(t, "example.com", "example.net")
	pub := testDNSPublisher(t, cf, true)
	dir := filepath.Join(t.TempDir(), "dns")
	var out, errs bytes.Buffer
	if code := dnsExportCommand(t.Context(), pub, nil, dir, &out, &errs); code != 0 {
		t.Fatalf("exit %d: %s", code, errs.String())
	}
	if want := filepath.Join(dir, "example.com.zone") + "\n" + filepath.Join(dir, "example.net.zone") + "\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
	data, err := os.ReadFile(filepath.Join(dir, "example.com.zone"))
	if err != nil || !strings.Contains(string(data), "$ORIGIN example.com.\n") {
		t.Errorf("example.com.zone = %s, %v", data, err)
	}
	if code := dnsExportCommand(t.Context(), pub, []string{"example.org"}, dir, &out, &errs); code != 1 || !strings.Contains(errs.String(), "example.org") {
		t.Errorf("a zone holding none: exit %d, %s", code, errs.String())
	}
	if code := runDNSCommand([]string{"export", "-x"}, &out, &errs); code != 2 {
		t.Errorf("usage: exit %d", code)
	}
}
