package dnscert

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/dnspub/cftest"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
)

// selfSigned is a certificate for names and its key, both PEM.
func selfSigned(names []string, notAfter time.Time) (string, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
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

type fixture struct {
	m    *Manager
	fake *moxtest.Server
	cf   *cftest.Server
	// fail makes the next orders fail; orders counts them.
	mu     sync.Mutex
	fail   bool
	orders int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{fake: moxtest.New(t), cf: cftest.New(t, "example.com")}
	server, err := mailadmin.NewMox(f.fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	f.m = &Manager{
		Directory: "https://acme.example.net/directory", Server: server, Background: t.Context(),
		Connect: func(context.Context) (dnspub.Provider, error) {
			return dnspub.New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", f.cf.Client())
		},
		Order: func(_ context.Context, names []string) (string, string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.orders++
			if f.fail {
				return "", "", errors.New("acme: urn:ietf:params:acme:error:rejectedIdentifier\nmore")
			}
			return selfSigned(names, time.Now().Add(90*24*time.Hour))
		},
	}
	return f
}

// An order is handed to mox; one that fails shows with its error until it
// goes through.
func TestManagerOrder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	f.fail = true
	f.m.Start([]string{"*.example.com"})
	f.m.Wait()
	list, err := f.m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].NotAfter != nil || list[0].LastError != "acme: urn:ietf:params:acme:error:rejectedIdentifier" {
		t.Errorf("after a failure = %+v", list)
	}
	f.fail = false
	f.m.Start([]string{"*.example.com"})
	f.m.Wait()
	list, err = f.m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].NotAfter == nil || list[0].LastError != "" {
		t.Errorf("after the order = %+v", list)
	}
	if _, ok := f.fake.Certificate("*.example.com"); !ok {
		t.Error("mox doesn't have it")
	}
	if err := f.m.Remove(ctx, "*.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := f.m.Remove(ctx, "*.example.com"); err != nil {
		t.Errorf("removing it again: %v", err)
	}
	if list, _ := f.m.List(ctx); len(list) != 0 {
		t.Errorf("after removing = %+v", list)
	}
}

// The daily pass orders again what has a third of its life left.
func TestManagerRenewDue(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	now := time.Now()
	f.fake.HandCertificate([]string{"*.example.com"}, now.Add(20*24*time.Hour))
	f.fake.HandCertificate([]string{"mail.example.com"}, now.Add(80*24*time.Hour))
	n, err := f.m.RenewDue(t.Context(), now)
	if err != nil || n != 1 || f.orders != 1 {
		t.Errorf("RenewDue = %d, %v; %d orders", n, err, f.orders)
	}
	f.fail = true
	f.fake.HandCertificate([]string{"*.example.com"}, now.Add(time.Hour))
	if _, err := f.m.RenewDue(t.Context(), now); err == nil {
		t.Error("a failed renewal isn't reported")
	}
	list, _ := f.m.List(t.Context())
	if list[0].Names[0] != "*.example.com" || list[0].NotAfter == nil || list[0].LastError == "" {
		t.Errorf("a failed renewal = %+v", list)
	}

	none := newFixture(t)
	none.m.Connect = func(context.Context) (dnspub.Provider, error) { return nil, nil }
	none.fake.HandCertificate([]string{"*.example.com"}, now.Add(time.Hour))
	if n, err := none.m.RenewDue(t.Context(), now); n != 0 || err != nil || none.orders != 0 {
		t.Errorf("without a provider: %d, %v", n, err)
	}
}

func TestManagerCheckNames(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := f.m.CheckNames(t.Context(), []string{"*.example.com", "mail.example.com"}); err != nil {
		t.Error(err)
	}
	var ne *NameError
	if err := f.m.CheckNames(t.Context(), []string{"example.com", "*.example.org"}); !errors.As(err, &ne) || ne.Name != "*.example.org" {
		t.Errorf("outside the zones: %v", err)
	}
}

// The proof's TXT goes beside others at the name, and only it is deleted.
func TestProof(t *testing.T) {
	t.Parallel()
	cf := cftest.New(t, "example.com")
	cf.Add("example.com", cftest.Record{Type: "TXT", Name: "_acme-challenge.example.com", Content: `"someone-else"`})
	prov, err := dnspub.New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
	if err != nil {
		t.Fatal(err)
	}
	p := proof{prov: prov, zone: "example.com", name: "_acme-challenge.example.com", value: "proof-value"}
	if err := p.present(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := cf.At("_acme-challenge.example.com", "TXT"); len(got) != 2 {
		t.Fatalf("records = %+v", got)
	}
	if err := p.cleanup(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := cf.At("_acme-challenge.example.com", "TXT"); len(got) != 1 || got[0].Content != `"someone-else"` {
		t.Errorf("after cleanup = %+v", got)
	}
}

// memAccounts keeps sealed keys in memory.
type memAccounts struct {
	mu    sync.Mutex
	keys  map[string][]byte
	saves int
}

func (a *memAccounts) AccountKey(_ context.Context, dir string) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	k, ok := a.keys[dir]
	if !ok {
		return nil, ErrNoAccount
	}
	return k, nil
}

func (a *memAccounts) SaveAccountKey(_ context.Context, dir string, sealed []byte) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.keys == nil {
		a.keys = map[string][]byte{}
	}
	a.saves++
	if _, ok := a.keys[dir]; !ok {
		a.keys[dir] = sealed
	}
	return nil
}

// adSealer seals by prefixing the associated data, so a key opens only for
// its own directory.
type adSealer struct{}

func (adSealer) Seal(plain, ad []byte) ([]byte, error) {
	return append(append([]byte{}, ad...), plain...), nil
}

func (adSealer) Open(sealed, ad []byte) ([]byte, error) {
	if !bytes.HasPrefix(sealed, ad) {
		return nil, errors.New("not sealed for this")
	}
	return sealed[len(ad):], nil
}

// One account key per directory, made once and kept sealed.
func TestAccountKey(t *testing.T) {
	t.Parallel()
	accounts := &memAccounts{}
	m := &Manager{Directory: "https://acme.example.net/directory", Accounts: accounts, Keys: adSealer{}}
	first, err := m.accountKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	again, err := m.accountKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !first.Public().(*ecdsa.PublicKey).Equal(again.Public()) || accounts.saves != 1 {
		t.Errorf("a second key was made: %d saves", accounts.saves)
	}
	if !bytes.HasPrefix(accounts.keys[m.Directory], AccountKeyColumn.AD(m.Directory)) {
		t.Error("not sealed for its directory")
	}
}
