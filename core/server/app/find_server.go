package app

import (
	"context"
	"log/slog"
	"net"
	"time"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/sieve"
	"github.com/eigenpost/eigenpost/core/server/smtp"
)

// serverTestTimeout bounds one server test.
const serverTestTimeout = 10 * time.Second

// TestServer checks a mail server an administrator named, without signing
// in: IMAP answers with its capabilities, SMTP to EHLO, Sieve to its
// greeting when there is one. It names the first that failed, "" when none
// did. The administrator named the hosts, so private addresses are allowed,
// as for hosts the operator file names.
func TestServer(logger *slog.Logger) func(ctx context.Context, s config.Server) string {
	dial := (&net.Dialer{Timeout: serverTestTimeout}).DialContext
	return func(ctx context.Context, s config.Server) string {
		ctx, cancel := context.WithTimeout(ctx, serverTestTimeout)
		defer cancel()
		if err := imap.ProbeCapabilities(ctx, dial, s.IMAP.Host, s.IMAP.Port, imap.TLSMode(s.IMAP.TLS)); err != nil {
			logger.Info("mail server test: IMAP didn't answer", "host", s.IMAP.Host, "port", s.IMAP.Port, "error", err)
			return "imap"
		}
		if err := smtp.Probe(ctx, dial, s.SMTP.Host, s.SMTP.Port, imap.TLSMode(s.SMTP.TLS)); err != nil {
			logger.Info("mail server test: SMTP didn't answer", "host", s.SMTP.Host, "port", s.SMTP.Port, "error", err)
			return "smtp"
		}
		if s.Sieve != nil {
			if err := sieve.Probe(ctx, dial, s.Sieve.Host, s.Sieve.Port, imap.TLSMode(s.Sieve.TLS)); err != nil {
				logger.Info("mail server test: Sieve didn't answer", "host", s.Sieve.Host, "port", s.Sieve.Port, "error", err)
				return "sieve"
			}
		}
		return ""
	}
}

// FindSieve looks for ManageSieve on an IMAP host given outright, on its
// usual port with STARTTLS.
func FindSieve(ctx context.Context, imapHost string) *config.Endpoint {
	ctx, cancel := context.WithTimeout(ctx, discovery.SieveTimeout)
	defer cancel()
	e := config.Endpoint{Host: imapHost, Port: 4190, TLS: config.StartTLS}
	if err := sieve.Probe(ctx, (&net.Dialer{}).DialContext, e.Host, e.Port, imap.TLSMode(e.TLS)); err != nil {
		return nil
	}
	return &e
}

// DiscoverServer finds a domain's servers as sign-in does, Sieve included.
func DiscoverServer(resolver *discovery.Resolver) func(ctx context.Context, domain string) (config.Server, error) {
	return func(ctx context.Context, domain string) (config.Server, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		found, err := resolver.Discover(ctx, domain)
		if err != nil {
			return config.Server{}, err
		}
		s := config.Server{IMAP: found.IMAP, SMTP: found.SMTP, Username: config.UsernameEmail}
		if found.Username != "postmaster@"+domain {
			s.Username = config.UsernameLocalPart
		}
		if e, ok := resolver.Sieve(ctx, domain, found.IMAP.Host); ok {
			s.Sieve = &e
		}
		return s, nil
	}
}
