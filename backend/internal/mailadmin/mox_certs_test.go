package mailadmin_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// selfSigned is a certificate for names and its key, both PEM.
func selfSigned(t *testing.T, notAfter time.Time, names ...string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
}

func TestMoxCertificates(t *testing.T) {
	t.Parallel()
	fake := moxtest.New(t)
	m, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	notAfter := time.Now().Add(90 * 24 * time.Hour).Truncate(time.Second)
	chain, key := selfSigned(t, notAfter, "*.example.com", "example.com")
	if err := m.CertificateAdd(ctx, chain, key); err != nil {
		t.Fatal(err)
	}
	// The same first name replaces it.
	chain2, key2 := selfSigned(t, notAfter.Add(time.Hour), "*.example.com")
	if err := m.CertificateAdd(ctx, chain2, key2); err != nil {
		t.Fatal(err)
	}
	list, err := m.Certificates(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Names[0] != "*.example.com" || !list[0].NotAfter.Equal(notAfter.Add(time.Hour)) {
		t.Errorf("Certificates = %+v", list)
	}
	// A key that isn't the certificate's is refused, and never shown.
	err = m.CertificateAdd(ctx, chain, key2)
	var rejected *mailadmin.ErrRejected
	if !errors.As(err, &rejected) || strings.Contains(err.Error(), "PRIVATE KEY") {
		t.Errorf("a bad pair: %v", err)
	}
	if err := m.CertificateRemove(ctx, "*.example.com"); err != nil {
		t.Fatal(err)
	}
	if list, err := m.Certificates(ctx); err != nil || len(list) != 0 {
		t.Errorf("after removing: %+v, %v", list, err)
	}

	fake.SetUpstream(true)
	if _, err := m.Certificates(ctx); !errors.Is(err, mailadmin.ErrNotSupported) {
		t.Errorf("upstream: %v", err)
	}
}
