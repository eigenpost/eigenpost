package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnscert"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/dnspub/cftest"
)

// selfSignedPEM stands in for a CA's certificate for names.
func selfSignedPEM(names []string) (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return "", "", err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})), nil
}

func newCertificatesFixture(t *testing.T, connected bool) (*mailAdminFixture, *dnscert.Manager) {
	t.Helper()
	f := newMailAdminFixture(t)
	cf := cftest.New(t, "example.com")
	certs := &dnscert.Manager{
		Server: f.h.Server, Background: t.Context(),
		Connect: func(context.Context) (dnspub.Provider, error) {
			if !connected {
				return nil, nil
			}
			return dnspub.New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
		},
		Order: func(_ context.Context, names []string) (string, string, error) { return selfSignedPEM(names) },
	}
	f.h, f.handler = newMailAdminHandlers(MailAdmin{Auth: f.auth, Server: f.h.Server, Activity: f.activity, Background: t.Context(), Certificates: certs}, time.Now)
	return f, certs
}

func TestMailAdminCertificates(t *testing.T) {
	t.Parallel()
	f, certs := newCertificatesFixture(t, true)
	if _, _, list := f.do(adminID, "GET", "/api/v1/admin/certificates", nil); len(list) != 0 {
		t.Errorf("before = %v", list)
	}
	for _, names := range [][]string{{}, {"*.*.example.com"}, {"example.com/x"}, {"a.*.example.com"}} {
		if out := f.expect("POST", "/api/v1/admin/certificates", map[string]any{"names": names}, 400, "invalid_request"); out["field"] != "names" {
			t.Errorf("%v = %v", names, out)
		}
	}
	out := f.expect("POST", "/api/v1/admin/certificates", map[string]any{"names": []string{"*.example.com", "mail.example.org"}}, 400, "name_not_in_zone")
	if out["field"] != "names" {
		t.Errorf("outside the zones = %v", out)
	}
	f.expect("POST", "/api/v1/admin/certificates", map[string]any{"names": []string{"*.Example.com", "example.com"}}, 202, "")
	certs.Wait()
	_, _, list := f.do(adminID, "GET", "/api/v1/admin/certificates", nil)
	if len(list) != 1 {
		t.Fatalf("after ordering = %v", list)
	}
	c := list[0].(map[string]any)
	if names := c["names"].([]any); len(names) != 2 || names[0] != "*.example.com" || c["lastError"] != nil {
		t.Errorf("certificate = %v", c)
	}
	if _, err := time.Parse(time.RFC3339, c["notAfter"].(string)); err != nil {
		t.Errorf("notAfter = %v", c["notAfter"])
	}
	f.expect("DELETE", "/api/v1/admin/certificates/*.example.com", nil, 204, "")
	f.expect("DELETE", "/api/v1/admin/certificates/*.example.com", nil, 204, "")
	if _, _, list := f.do(adminID, "GET", "/api/v1/admin/certificates", nil); len(list) != 0 {
		t.Errorf("after removing = %v", list)
	}
	f.activity.expect(t, adminID+" dns.certificate *.example.com", adminID+" dns.certificate *.example.com", adminID+" dns.certificate *.example.com")
}

// Without a provider every certificate route answers 409; without a bundled
// server, 404.
func TestMailAdminCertificatesWithoutProvider(t *testing.T) {
	t.Parallel()
	f, _ := newCertificatesFixture(t, false)
	f.expect("GET", "/api/v1/admin/certificates", nil, 409, "no_dns_provider")
	f.expect("POST", "/api/v1/admin/certificates", map[string]any{"names": []string{"*.example.com"}}, 409, "no_dns_provider")
	f.expect("DELETE", "/api/v1/admin/certificates/*.example.com", nil, 409, "no_dns_provider")

	none := newMailAdminFixture(t)
	none.h, none.handler = newMailAdminHandlers(MailAdmin{Auth: none.auth, Background: t.Context()}, time.Now)
	none.expect("GET", "/api/v1/admin/certificates", nil, 404, "not_found")
	none.expect("POST", "/api/v1/admin/certificates", map[string]any{"names": []string{"*.example.com"}}, 404, "not_found")
}
