package answers

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"time"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/dnspub"
)

// Needed is the address record of each name, and of more hosts, on a server with these addresses of its own.
func (a Answers) Needed(own []netip.Addr, more ...string) []dnspub.Record {
	if ip, err := netip.ParseAddr(a.PublicIP); err == nil {
		own = []netip.Addr{ip}
	}
	return dnspub.Addresses(append(a.Hosts(), more...), own)
}

// Lead reports whether each of hosts leads to this server and nowhere else. An IPv6 address nobody set a
// record for doesn't count: the server then goes without.
func Lead(hosts []string, states []dnspub.Status) bool {
	for _, host := range hosts {
		if !slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.Name == host && s.State == dnspub.StatePublished }) ||
			slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.Name == host && s.State == dnspub.StateWrong }) {
			return false
		}
	}
	return true
}

// Publish sets needed, the records of hosts, at the provider d. One with another value is replaced only with
// replace.
func Publish(ctx context.Context, client *http.Client, d DNS, hosts []string, needed []dnspub.Record, replace bool) error {
	conf := config.DNS{Provider: d.Provider, Fields: d.Fields}
	reach, err := dnspub.CheckToken(ctx, conf, d.Token, client, hosts)
	if err != nil {
		return err
	}
	if len(reach.Missing) > 0 {
		return &dnspub.TokenError{Problem: dnspub.ProblemNoZone}
	}
	prov, err := dnspub.New(conf, d.Token, client)
	if err != nil {
		return err
	}
	_, err = dnspub.PublishHosts(ctx, prov, needed, replace)
	return err
}

// HTTPClient is a client that trusts the certificate authorities in the file extraCA too, "" for none.
func HTTPClient(extraCA string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if extraCA != "" {
		roots, err := x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(extraCA)
		if err != nil {
			return nil, err
		}
		if !roots.AppendCertsFromPEM(b) {
			return nil, fmt.Errorf("%s holds no certificate", extraCA)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: transport, Timeout: 30 * time.Second}, nil
}
