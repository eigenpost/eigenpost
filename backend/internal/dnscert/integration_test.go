//go:build integration

package dnscert

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/dnspub/cftest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// mailHost is the test mox's host name, in the test DNS.
const mailHost = "mail.example.test"

// testDNS sets records in the test DNS through its management API.
type testDNS string

func (d testDNS) post(t *testing.T, path string, body any) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post("http://"+net.JoinHostPort(string(d), "8055")+path, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Error(err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("test DNS %s: HTTP %d", path, resp.StatusCode)
	}
}

// txt reports whether the test DNS answers value at name.
func (d testDNS) txt(ctx context.Context, _, name, value string) (bool, error) {
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, net.JoinHostPort(string(d), "8053"))
	}}
	list, err := r.LookupTXT(ctx, name)
	return slices.Contains(list, value), err
}

// served is the chain the test mox serves on port 443 to a visitor asking
// for host.
func served(t *testing.T, moxHost, host string) []*x509.Certificate {
	t.Helper()
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Minute}, "tcp", net.JoinHostPort(moxHost, "443"),
		// Checked below against the CA's root, which changes every start.
		&tls.Config{ServerName: host, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.ConnectionState().PeerCertificates
}

// A wildcard certificate is ordered by DNS proof through the fake Cloudflare,
// which writes to the test DNS the CA reads; mox serves it on HTTPS for a name
// under it, keeps its own certificate for incoming SMTP, and the renewal pass
// replaces it.
func TestCertificateByDNSProof(t *testing.T) {
	directory, dnsHost, moxHost := os.Getenv("EIGENPOST_TEST_ACME_DIRECTORY"), os.Getenv("EIGENPOST_TEST_ACME_DNS"), os.Getenv("EIGENPOST_TEST_ACME_MOX_HOST")
	if directory == "" || dnsHost == "" || moxHost == "" {
		t.Skip("EIGENPOST_TEST_ACME_DIRECTORY, EIGENPOST_TEST_ACME_DNS and EIGENPOST_TEST_ACME_MOX_HOST not set")
	}
	ctx := t.Context()
	dns := testDNS(dnsHost)

	ips, err := net.DefaultResolver.LookupHost(ctx, moxHost)
	if err != nil {
		t.Fatal(err)
	}

	cf := cftest.New(t, "example.test")
	cf.Changed = func(r cftest.Record, added bool) {
		if r.Type != "TXT" {
			return
		}
		if !added {
			dns.post(t, "/clear-txt", map[string]string{"host": r.Name + "."})
			return
		}
		value, err := strconv.Unquote(r.Content)
		if err != nil {
			t.Errorf("TXT %s: %v", r.Content, err)
			return
		}
		dns.post(t, "/set-txt", map[string]string{"host": r.Name + ".", "value": value})
	}
	// By address: mox answers its admin interface only to its own name or an IP.
	server, err := mailadmin.NewMox("http://"+net.JoinHostPort(ips[0], "1080")+"/admin/", "moxadmin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Certificates(ctx); errors.Is(err, mailadmin.ErrNotSupported) {
		t.Skip("this mox takes no handed-in certificates")
	} else if err != nil {
		t.Fatal(err)
	}
	m := &Manager{
		Directory: directory, Accounts: &memAccounts{}, Keys: adSealer{}, Server: server, Background: ctx,
		Connect: func(context.Context) (dnspub.Provider, error) {
			return dnspub.New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
		},
		Propagated: dns.txt,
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
	if left := cf.At("_acme-challenge.example.test", "TXT"); len(left) != 0 {
		t.Errorf("the proof stayed: %+v", left)
	}

	// Served on HTTPS for a name under the wildcard, issued by the CA.
	chain := served(t, moxHost, mailHost)
	if !slices.Equal(chain[0].DNSNames, names) {
		t.Fatalf("HTTPS serves %v, want %v", chain[0].DNSNames, names)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caRoot(t, directory))
	intermediates := x509.NewCertPool()
	for _, c := range chain[1:] {
		intermediates.AddCert(c)
	}
	if _, err := chain[0].Verify(x509.VerifyOptions{DNSName: mailHost, Roots: roots, Intermediates: intermediates}); err != nil {
		t.Errorf("the served certificate: %v", err)
	}

	// Incoming SMTP keeps mox's own, for DANE.
	if own := smtpCertificate(t, moxHost); slices.Equal(own.DNSNames, names) || !slices.Equal(own.DNSNames, []string{mailHost}) {
		t.Errorf("SMTP serves %v, want mox's own for %s", own.DNSNames, mailHost)
	}

	// Two days on, the CA's 31-day certificate has a third of its life left
	// as the pass counts it: it orders again.
	renewed, err := m.RenewDue(ctx, time.Now().Add(2*24*time.Hour))
	if err != nil || renewed != 1 {
		t.Fatalf("renewal: %d, %v", renewed, err)
	}
	again := served(t, moxHost, mailHost)
	if !slices.Equal(again[0].DNSNames, names) || again[0].SerialNumber.Cmp(chain[0].SerialNumber) == 0 {
		t.Errorf("after renewal HTTPS serves %v serial %v, before serial %v", again[0].DNSNames, again[0].SerialNumber, chain[0].SerialNumber)
	}
}

// caRoot is the CA's root, PEM, from Pebble's management API beside its
// directory; it changes every start.
func caRoot(t *testing.T, directory string) []byte {
	t.Helper()
	u, err := url.Parse(directory)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("https://" + net.JoinHostPort(u.Hostname(), "15000") + "/roots/0")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("the CA's root: HTTP %d, %v", resp.StatusCode, err)
	}
	return data
}

// smtpCertificate is the certificate mox shows incoming SMTP after STARTTLS
// for the mail host. mox fetches it from the CA at the first such visit.
func smtpCertificate(t *testing.T, moxHost string) *x509.Certificate {
	t.Helper()
	c, err := smtp.DialStartTLS(net.JoinHostPort(moxHost, "25"), &tls.Config{ServerName: mailHost, InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// The handshake happens at the first command after STARTTLS.
	if err := c.Noop(); err != nil {
		t.Fatal(err)
	}
	state, ok := c.TLSConnectionState()
	if !ok || len(state.PeerCertificates) == 0 {
		t.Fatal("no TLS after STARTTLS")
	}
	return state.PeerCertificates[0]
}
