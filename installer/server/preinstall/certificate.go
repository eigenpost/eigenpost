package preinstall

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
)

// certificate gets the page its HTTPS at the server's address: no name leads here yet, and a password for
// the server's DNS may be typed on it. Let's Encrypt gives certificates for addresses, for some six days.
//
// shortcut: it isn't renewed; a setup left open longer than that is opened again, which orders a new one.
type certificate struct {
	ip        netip.Addr
	dir       string // keeps it, so that opening the page again orders no other
	directory string // the certificate authority's
	client    *http.Client

	mu         sync.Mutex
	challenges map[string]string // path → answer
	cert       *tls.Certificate
	err        error
}

const certificateFile = "certificate.pem"

// get makes c ready, or says why it can't be.
func (c *certificate) get(ctx context.Context) {
	cert, err := c.kept()
	if err != nil {
		cert, err = c.order(ctx)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cert, c.err = cert, err
}

// state is whether the page can be opened: ready, or not with an error, or neither yet.
func (c *certificate) state() (ready bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cert != nil, c.err
}

func (c *certificate) forClient(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cert == nil {
		return nil, errors.New("no certificate yet")
	}
	return c.cert, nil
}

func (c *certificate) kept() (*tls.Certificate, error) {
	b, err := os.ReadFile(filepath.Join(c.dir, certificateFile))
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(b, b)
	if err != nil {
		return nil, err
	}
	if err := cert.Leaf.VerifyHostname(c.ip.String()); err != nil {
		return nil, err
	}
	if time.Until(cert.Leaf.NotAfter) < 24*time.Hour {
		return nil, errors.New("about to expire")
	}
	return &cert, nil
}

func (c *certificate) order(ctx context.Context) (*tls.Certificate, error) {
	account, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	ca := &acme.Client{Key: account, DirectoryURL: c.directory, HTTPClient: c.client, UserAgent: "Eigenpost"}
	if _, err := ca.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil {
		return nil, fmt.Errorf("the certificate authority: %w", err)
	}
	// The only profile Let's Encrypt gives addresses certificates in.
	order, err := ca.AuthorizeOrder(ctx, acme.IPIDs(c.ip.String()), acme.WithOrderIssuanceProfile("shortlived"))
	if err != nil {
		return nil, fmt.Errorf("ordering a certificate for %s: %w", c.ip, err)
	}
	for _, url := range order.AuthzURLs {
		if err := c.prove(ctx, ca, url); err != nil {
			return nil, fmt.Errorf("a certificate for %s: %w", c.ip, err)
		}
	}
	if order, err = ca.WaitOrder(ctx, order.URI); err != nil {
		return nil, fmt.Errorf("a certificate for %s: %w", c.ip, err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	request, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{IPAddresses: []net.IP{c.ip.AsSlice()}}, key)
	if err != nil {
		return nil, err
	}
	chain, _, err := ca.CreateCertFromOrder(ctx, order, request, true)
	if err != nil {
		return nil, fmt.Errorf("a certificate for %s: %w", c.ip, err)
	}
	return c.keep(key, chain)
}

// prove answers the authority's question on port 80 that this server has the address.
func (c *certificate) prove(ctx context.Context, ca *acme.Client, url string) error {
	authz, err := ca.GetAuthorization(ctx, url)
	if err != nil {
		return err
	}
	if authz.Status == acme.StatusValid {
		return nil
	}
	for _, challenge := range authz.Challenges {
		if challenge.Type != "http-01" {
			continue
		}
		answer, err := ca.HTTP01ChallengeResponse(challenge.Token)
		if err != nil {
			return err
		}
		c.mu.Lock()
		c.challenges = map[string]string{ca.HTTP01ChallengePath(challenge.Token): answer}
		c.mu.Unlock()
		if _, err := ca.Accept(ctx, challenge); err != nil {
			return err
		}
		_, err = ca.WaitAuthorization(ctx, authz.URI)
		return err
	}
	return errors.New("the authority offers no check over port 80")
}

func (c *certificate) keep(key *ecdsa.PrivateKey, chain [][]byte) (*tls.Certificate, error) {
	secret, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	blocks := []*pem.Block{{Type: "PRIVATE KEY", Bytes: secret}}
	for _, der := range chain {
		blocks = append(blocks, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	for _, block := range blocks {
		if err := pem.Encode(&b, block); err != nil {
			return nil, err
		}
	}
	cert, err := tls.X509KeyPair(b.Bytes(), b.Bytes())
	if err != nil {
		return nil, err
	}
	return &cert, os.WriteFile(filepath.Join(c.dir, certificateFile), b.Bytes(), 0o600)
}

// plain answers port 80: the authority's question, whether the page is ready, and the way to it. The page
// itself is never there.
func (c *certificate) plain(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	answer, asked := c.challenges[r.URL.Path]
	c.mu.Unlock()
	if asked {
		w.Header().Set("Content-Type", "application/octet-stream")
		// The authority sees a broken answer itself.
		_, _ = w.Write([]byte(answer))
		return
	}
	if r.URL.Path == ReadyPath {
		answerReady(w, c.state)
		return
	}
	host := c.ip.String()
	if c.ip.Is6() {
		host = "[" + host + "]"
	}
	http.Redirect(w, r, "https://"+host+"/", http.StatusFound)
}
