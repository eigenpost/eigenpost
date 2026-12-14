package dnscert

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// Accounts keeps each directory's sealed account key; *PostgresAccounts is
// one.
type Accounts interface {
	// AccountKey is ErrNoAccount when none is kept.
	AccountKey(ctx context.Context, directory string) ([]byte, error)
	SaveAccountKey(ctx context.Context, directory string, sealed []byte) error
}

// Sealer seals and opens the account key. *secrets.Keyring is one.
type Sealer interface {
	Seal(plaintext, ad []byte) ([]byte, error)
	Open(ciphertext, ad []byte) ([]byte, error)
}

// Certificate is one certificate as the API shows it: NotAfter is nil until
// mox serves it, LastError "" when the last order went through.
type Certificate struct {
	Names     []string
	NotAfter  *time.Time
	LastError string
}

const (
	// orderTimeout bounds one order, the DNS proofs' waits included.
	orderTimeout = 10 * time.Minute
	// propagationTimeout is how long a proof's TXT record may take to reach
	// the zone's own name servers.
	propagationTimeout = 2 * time.Minute
	// assumedLife stands for a certificate's life when renewing: mox gives
	// only its end. shortcut: right for Let's Encrypt's 90 days; a CA issuing
	// for much longer is renewed early, one for shorter on each daily pass.
	assumedLife = 90 * 24 * time.Hour
)

// Manager orders certificates by DNS proof and hands them to mox.
type Manager struct {
	Directory string
	Accounts  Accounts
	Keys      Sealer
	// Connect is the DNS provider in force, nil when none is connected.
	Connect func(ctx context.Context) (dnspub.Provider, error)
	Server  *mailadmin.Mox
	// Background is what orders run under once their request has its answer.
	Background context.Context
	// Propagated reports whether the zone's own name servers answer value
	// at name; nil asks them over DNS.
	Propagated func(ctx context.Context, zone, name, value string) (bool, error)
	// Order orders a certificate for names; nil orders from Directory over
	// ACME, proving each name through the provider.
	Order func(ctx context.Context, names []string) (chainPEM, keyPEM string, err error)

	// one order runs at a time.
	ordering sync.Mutex
	mu       sync.Mutex
	// pending are the orders mox doesn't serve yet, and those whose last
	// order failed, by first name. shortcut: in memory; a restart forgets
	// a failure until the next daily pass meets it again.
	pending map[string]Certificate
	wg      sync.WaitGroup
}

// ErrNoProvider means no DNS provider is connected.
var ErrNoProvider = dnspub.ErrNoProvider

// NameError is a name in no zone the token reaches.
type NameError struct{ Name string }

func (e *NameError) Error() string {
	return "dnscert: " + e.Name + " is in no zone the DNS token reaches"
}

// CheckNames reports a name that isn't in a zone the provider reaches, as a
// *NameError, or ErrNoProvider.
func (m *Manager) CheckNames(ctx context.Context, names []string) error {
	prov, err := m.connect(ctx)
	if err != nil {
		return err
	}
	zones, err := dnspub.Zones(ctx, prov)
	if err != nil {
		return err
	}
	for _, n := range names {
		if dnspub.ZoneFor(strings.TrimPrefix(n, "*."), zones) == "" {
			return &NameError{Name: n}
		}
	}
	return nil
}

func (m *Manager) connect(ctx context.Context) (dnspub.Provider, error) {
	if m.Connect == nil {
		return nil, ErrNoProvider
	}
	prov, err := m.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if prov == nil {
		return nil, ErrNoProvider
	}
	return prov, nil
}

// List is every certificate mox serves that Eigenpost handed it, and those
// ordered but not served yet or whose last order failed.
func (m *Manager) List(ctx context.Context) ([]Certificate, error) {
	served, err := m.Server.Certificates(ctx)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Certificate, 0, len(served)+len(m.pending))
	firsts := map[string]bool{}
	for _, c := range served {
		if len(c.Names) == 0 {
			continue
		}
		notAfter := c.NotAfter
		out = append(out, Certificate{Names: c.Names, NotAfter: &notAfter, LastError: m.pending[c.Names[0]].LastError})
		firsts[c.Names[0]] = true
	}
	for first, c := range m.pending {
		if !firsts[first] {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Certificate) int { return strings.Compare(a.Names[0], b.Names[0]) })
	return out, nil
}

// Start orders a certificate for names in the background.
func (m *Manager) Start(names []string) {
	m.note(names, "")
	m.wg.Go(func() {
		background := m.Background
		if background == nil {
			background = context.Background()
		}
		m.renew(background, names)
	})
}

// Wait waits for the orders started; for tests and shutdown.
func (m *Manager) Wait() { m.wg.Wait() }

// note keeps names as ordered, with the last error ("" while ordering).
func (m *Manager) note(names []string, lastError string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil {
		m.pending = map[string]Certificate{}
	}
	m.pending[names[0]] = Certificate{Names: names, LastError: lastError}
}

// renew orders names and hands the certificate to mox. A failure is logged
// and kept as the certificate's last error.
func (m *Manager) renew(ctx context.Context, names []string) error {
	ctx, cancel := context.WithTimeout(ctx, orderTimeout)
	defer cancel()
	m.ordering.Lock()
	defer m.ordering.Unlock()
	order := m.Order
	if order == nil {
		order = m.acmeOrder
	}
	chain, key, err := order(ctx, names)
	if err == nil {
		err = m.Server.CertificateAdd(ctx, chain, key)
	}
	if err != nil {
		slog.Default().WarnContext(ctx, "dnscert: ordering a certificate failed", "names", strings.Join(names, ","), "error", err)
		m.note(names, oneLine(err))
		return err
	}
	slog.Default().InfoContext(ctx, "dnscert: a certificate was ordered and handed to the mail server", "names", strings.Join(names, ","))
	m.mu.Lock()
	delete(m.pending, names[0])
	m.mu.Unlock()
	return nil
}

// oneLine is err's first line.
func oneLine(err error) string {
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}

// Remove has mox stop serving the certificate whose first name is name, and
// forgets an order for it. One that isn't there is no error.
func (m *Manager) Remove(ctx context.Context, name string) error {
	m.mu.Lock()
	delete(m.pending, name)
	m.mu.Unlock()
	served, err := m.Server.Certificates(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(served, func(c mailadmin.MoxCertificate) bool { return len(c.Names) > 0 && c.Names[0] == name }) {
		return nil
	}
	return m.Server.CertificateRemove(ctx, name)
}

// RenewDue orders again each certificate mox serves with a third of its life
// left, and says how many it renewed. Without a provider there is nothing to
// do. It goes on past a failing one, returning every failure joined; each is
// tried again on the next pass.
func (m *Manager) RenewDue(ctx context.Context, now time.Time) (int64, error) {
	if _, err := m.connect(ctx); errors.Is(err, ErrNoProvider) {
		return 0, nil
	}
	served, err := m.Server.Certificates(ctx)
	if errors.Is(err, mailadmin.ErrNotSupported) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var renewed int64
	var first error
	for _, c := range served {
		if len(c.Names) == 0 || c.NotAfter.Sub(now) > assumedLife/3 {
			continue
		}
		if err := m.renew(ctx, c.Names); err != nil {
			first = errors.Join(first, err)
			continue
		}
		renewed++
	}
	return renewed, first
}

// acmeOrder orders a certificate for names from the directory, proving each
// name with a TXT record at _acme-challenge that is deleted after, and
// answers the chain and a new ECDSA P-256 key, PEM.
func (m *Manager) acmeOrder(ctx context.Context, names []string) (string, string, error) {
	prov, err := m.connect(ctx)
	if err != nil {
		return "", "", err
	}
	zones, err := dnspub.Zones(ctx, prov)
	if err != nil {
		return "", "", err
	}
	accountKey, err := m.accountKey(ctx)
	if err != nil {
		return "", "", err
	}
	client := &acme.Client{Key: accountKey, DirectoryURL: m.Directory}
	if _, err := client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return "", "", fmt.Errorf("dnscert: register the ACME account: %w", err)
	}
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(names...))
	if err != nil {
		return "", "", fmt.Errorf("dnscert: start the order: %w", err)
	}
	for _, u := range order.AuthzURLs {
		if err := m.prove(ctx, client, prov, zones, u); err != nil {
			return "", "", err
		}
	}
	if order, err = client.WaitOrder(ctx, order.URI); err != nil {
		return "", "", fmt.Errorf("dnscert: the order: %w", err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: names}, key)
	if err != nil {
		return "", "", err
	}
	der, _, err := client.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return "", "", fmt.Errorf("dnscert: finish the order: %w", err)
	}
	var chain strings.Builder
	for _, c := range der {
		chain.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c}))
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", "", err
	}
	return chain.String(), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})), nil
}

// prove answers one authorization's DNS challenge.
func (m *Manager) prove(ctx context.Context, client *acme.Client, prov dnspub.Provider, zones []string, authzURL string) error {
	z, err := client.GetAuthorization(ctx, authzURL)
	if err != nil {
		return fmt.Errorf("dnscert: read an authorization: %w", err)
	}
	if z.Status == acme.StatusValid {
		return nil
	}
	i := slices.IndexFunc(z.Challenges, func(c *acme.Challenge) bool { return c.Type == "dns-01" })
	if i < 0 {
		return fmt.Errorf("dnscert: %s: the CA offers no DNS proof", z.Identifier.Value)
	}
	value, err := client.DNS01ChallengeRecord(z.Challenges[i].Token)
	if err != nil {
		return err
	}
	name := "_acme-challenge." + z.Identifier.Value
	zone := dnspub.ZoneFor(name, zones)
	if zone == "" {
		return &NameError{Name: z.Identifier.Value}
	}
	solver := proof{prov: prov, zone: zone, name: name, value: value}
	if err := solver.present(ctx); err != nil {
		return err
	}
	defer func() {
		// Deleted even when the order is over or cancelled.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := solver.cleanup(cleanup); err != nil {
			slog.Default().WarnContext(ctx, "dnscert: deleting a DNS proof failed", "name", name, "error", err)
		}
	}()
	if err := m.waitPropagated(ctx, zone, name, value); err != nil {
		return err
	}
	if _, err := client.Accept(ctx, z.Challenges[i]); err != nil {
		return fmt.Errorf("dnscert: %s: accept the proof: %w", z.Identifier.Value, err)
	}
	if _, err := client.WaitAuthorization(ctx, z.URI); err != nil {
		return fmt.Errorf("dnscert: %s: the proof: %w", z.Identifier.Value, err)
	}
	return nil
}

// waitPropagated polls until the zone's name servers answer the proof.
func (m *Manager) waitPropagated(ctx context.Context, zone, name, value string) error {
	check := m.Propagated
	if check == nil {
		check = authoritative
	}
	ctx, cancel := context.WithTimeout(ctx, propagationTimeout)
	defer cancel()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		ok, err := check(ctx, zone, name, value)
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("dnscert: %s didn't reach the zone's name servers: %w", name, errors.Join(err, ctx.Err()))
		case <-tick.C:
		}
	}
}

// accountKey is the directory's account key, made and kept sealed the
// first time.
func (m *Manager) accountKey(ctx context.Context) (crypto.Signer, error) {
	ad := AccountKeyColumn.AD(m.Directory)
	sealed, err := m.Accounts.AccountKey(ctx, m.Directory)
	if errors.Is(err, ErrNoAccount) {
		if err := m.newAccountKey(ctx, ad); err != nil {
			return nil, err
		}
		// Another order may have kept its key first; that one stands.
		sealed, err = m.Accounts.AccountKey(ctx, m.Directory)
	}
	if err != nil {
		return nil, err
	}
	der, err := m.Keys.Open(sealed, ad)
	if err != nil {
		return nil, fmt.Errorf("dnscert: open the account key: %w", err)
	}
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("dnscert: read the account key: %w", err)
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, errors.New("dnscert: the account key can't sign")
	}
	return signer, nil
}

// newAccountKey makes an account key and keeps it sealed with ad.
func (m *Manager) newAccountKey(ctx context.Context, ad []byte) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	sealed, err := m.Keys.Seal(der, ad)
	if err != nil {
		return fmt.Errorf("dnscert: seal the account key: %w", err)
	}
	return m.Accounts.SaveAccountKey(ctx, m.Directory, sealed)
}

// Connected reports whether a DNS provider is connected; a nil Manager has
// none.
func (m *Manager) Connected(ctx context.Context) bool {
	if m == nil {
		return false
	}
	_, err := m.connect(ctx)
	return err == nil
}
