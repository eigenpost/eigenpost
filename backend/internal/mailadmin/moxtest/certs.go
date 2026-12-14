package moxtest

import (
	"crypto/tls"
	"crypto/x509"
	"slices"
	"strings"
	"time"
)

// handedCert is a certificate handed to the fork, as it keeps one.
type handedCert struct {
	Names    []string
	NotAfter time.Time
	chain    string
}

func init() {
	functions["CertificateAdd"] = function{2, (*Server).certificateAdd}
	functions["Certificates"] = function{0, (*Server).certificates}
	functions["CertificateRemove"] = function{1, (*Server).certificateRemove}
	for _, f := range []string{"CertificateAdd", "Certificates", "CertificateRemove"} {
		forkOnly[f] = true
	}
}

// certificateAdd checks the pair and its dates as the fork does, and
// replaces one with the same first name.
func (s *Server) certificateAdd(p params) (any, *refusal) {
	chain, key := p.str(0), p.str(1)
	pair, err := tls.X509KeyPair([]byte(chain), []byte(key))
	if err != nil {
		return nil, userError("certificate and key don't form a pair: %v", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, userError("parsing certificate: %v", err)
	}
	if now := time.Now(); now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
		return nil, userError("certificate is not valid now")
	}
	if len(leaf.DNSNames) == 0 {
		return nil, userError("certificate names no host")
	}
	if s.certs == nil {
		s.certs = map[string]handedCert{}
	}
	names := make([]string, len(leaf.DNSNames))
	for i, n := range leaf.DNSNames {
		names[i] = strings.ToLower(n)
	}
	s.certs[names[0]] = handedCert{Names: names, NotAfter: leaf.NotAfter, chain: chain}
	return nil, nil
}

func (s *Server) certificates(params) (any, *refusal) {
	out := []handedCert{}
	for _, c := range s.certs {
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b handedCert) int { return strings.Compare(a.Names[0], b.Names[0]) })
	return out, nil
}

func (s *Server) certificateRemove(p params) (any, *refusal) {
	name := strings.ToLower(p.str(0))
	if _, ok := s.certs[name]; !ok {
		return nil, userError("no certificate for %s", name)
	}
	delete(s.certs, name)
	return nil, nil
}

// Certificate is the chain handed in for first name name.
func (s *Server) Certificate(name string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.certs[name]
	return c.chain, ok
}

// HandCertificate puts a certificate in as if handed in earlier.
func (s *Server) HandCertificate(names []string, notAfter time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.certs == nil {
		s.certs = map[string]handedCert{}
	}
	s.certs[names[0]] = handedCert{Names: names, NotAfter: notAfter}
}
