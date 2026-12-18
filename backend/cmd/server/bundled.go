package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/webmail/admin/server/adminapi"
	"github.com/eigenpost/webmail/admin/server/publicaddr"
	"github.com/eigenpost/webmail/core/server/auth"
	"github.com/eigenpost/webmail/core/server/changes"
	"github.com/eigenpost/webmail/core/server/config"
	"github.com/eigenpost/webmail/core/server/discovery"
	"github.com/eigenpost/webmail/core/server/identity"
	"github.com/eigenpost/webmail/core/server/mailadmin"
)

// bundledServer is the mail server installed beside Eigenpost, when the operator
// file names one.
type bundledServer struct {
	config config.Bundled
	mox    *mailadmin.Mox
	// webmail is the client for everything the webmail does, mox itself until
	// limitWebmail.
	webmail *mailadmin.Mox
	// identity is its identity service as Eigenpost's client, and mail the
	// system mail it makes; nil without the service.
	identity *identity.Client
	mail     *serverMail
}

// newBundled returns the operator file's bundled server, nil when it names none.
func newBundled(cfg *config.Config) (*bundledServer, error) {
	b, ok := cfg.Bundled()
	if !ok {
		return nil, nil
	}
	mox, err := mailadmin.NewMox(b.AdminURL, string(b.AdminPassword))
	if err != nil {
		return nil, fmt.Errorf("bundled server: %w", err)
	}
	return &bundledServer{config: b, mox: mox, webmail: mox}, nil
}

// limitWebmail has everything the webmail does sign in with a key of its own,
// which can do no more than that, instead of the administrator password. Only the
// running server calls it: making a key ends the previous one.
func (b *bundledServer) limitWebmail() error {
	if b == nil {
		return nil
	}
	webmail, err := b.mox.Webmail()
	if err != nil {
		return fmt.Errorf("bundled server: %w", err)
	}
	b.webmail = webmail
	return nil
}

// useServerMail has the bundled server make Eigenpost's own mail when it has
// its identity service: in the brands brandsOf gives, by domain and address.
func (b *bundledServer) useServerMail(cfg *config.Config, brandsOf func() map[string]*config.Brand, logger *slog.Logger) {
	if b == nil || b.identity == nil {
		return
	}
	b.mail = &serverMail{client: b.identity, cfg: cfg, brandsOf: brandsOf, imapHost: b.config.IMAP.Host, logger: logger}
}

// resolverOptions routes the bundled server's domains to it; none without one.
func (b *bundledServer) resolverOptions() []discovery.Option {
	if b == nil {
		return nil
	}
	return []discovery.Option{discovery.WithBundledDomains(func(ctx context.Context) ([]string, error) {
		domains, err := b.webmail.Domains(ctx)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(domains))
		for _, d := range domains {
			// A disabled domain neither sends nor receives, so nobody signs in to it.
			if !d.Disabled {
				names = append(names, d.Name)
			}
		}
		return names, nil
	})}
}

// firstRefresh reads the bundled server's domains before anyone signs in, so
// their addresses don't go to discovery in the meantime. A failure is logged:
// the regular readings try again.
func (b *bundledServer) firstRefresh(resolver *discovery.Resolver, logger *slog.Logger) {
	if b == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := resolver.Refresh(ctx); err != nil {
		logger.Warn("bundled mail server not answering; its domains are routed once it does", "error", err)
		return
	}
	logger.Info("bundled mail server", "admin", b.config.AdminURL, "domains", len(resolver.BundledDomainList()))
}

// refreshDomains reads the bundled server's domains again after a change made
// through Eigenpost, and has the other services read them too.
func refreshDomains(resolver *discovery.Resolver, notices *changes.Notices) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		notices.Announce(ctx, changes.Domains, "")
		return resolver.Refresh(ctx)
	}
}

// relaxDKIM has every domain on the bundled server sign DKIM in relaxed mode:
// mox made a domain's first keys in simple mode, which breaks when a receiver
// such as Microsoft rewraps headers. A failure is only logged; the next start
// tries again.
func (b *bundledServer) relaxDKIM(ctx context.Context, logger *slog.Logger) {
	if b == nil {
		return
	}
	changed, err := b.mox.RelaxDKIMEverywhere(ctx)
	for _, domain := range changed {
		logger.Info("DKIM now signs in relaxed mode", "domain", domain)
	}
	if err != nil {
		logger.Warn("could not have every domain sign DKIM in relaxed mode", "error", err)
	}
}

// keepHistory has every mailbox on the bundled server keep its delivery
// history, for those that keep none, such as mailboxes made before Eigenpost
// did this or outside it. A failure is only logged: the history is missing
// meanwhile, and the next start tries again.
func (b *bundledServer) keepHistory(ctx context.Context, logger *slog.Logger) {
	if b == nil {
		return
	}
	if err := b.mox.KeepHistoryEverywhere(ctx); err != nil {
		logger.Warn("could not have every mailbox keep its delivery history", "error", err)
	}
}

// authOptions lets invitations and password changes on the bundled server's
// domains go through it; none without one.
func (b *bundledServer) authOptions(resolver *discovery.Resolver) []auth.ServiceOption {
	if b == nil {
		return nil
	}
	return []auth.ServiceOption{auth.WithBundled(b.config.IMAP.Host, b.config.Sieve != nil, func(domain string) auth.BundledServer {
		if !resolver.ServesBundled(domain) {
			return nil
		}
		return b.webmail
	})}
}

// domainSender sends mail about the bundled server's mailboxes from each
// domain's own noreply; nil without one.
func (b *bundledServer) domainSender() *domainSender {
	if b == nil {
		return nil
	}
	return newDomainSender(b.webmail, b.config.SMTP)
}

// server is the bundled server's administration client, nil without one.
func (b *bundledServer) server() *mailadmin.Mox {
	if b == nil {
		return nil
	}
	return b.mox
}

// secondFactorRequired reports whether an address's domain on the bundled
// server requires a second factor; nil without one. A domain the server
// doesn't serve requires none.
func (b *bundledServer) secondFactorRequired() func(ctx context.Context, address string) (bool, error) {
	if b == nil {
		return nil
	}
	return func(ctx context.Context, address string) (bool, error) {
		_, domain, ok := strings.Cut(address, "@")
		if !ok {
			return false, nil
		}
		conf, err := b.webmail.DomainConfig(ctx, strings.ToLower(domain))
		if errors.Is(err, mailadmin.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return conf.SecondFactorRequired, nil
	}
}

// listening reads where the bundled server takes connections, for its public
// addresses; nil without one.
func (b *bundledServer) listening() func(ctx context.Context) (publicaddr.Listening, error) {
	if b == nil {
		return nil
	}
	return func(ctx context.Context) (publicaddr.Listening, error) {
		l, err := b.mox.Listening(ctx)
		if err != nil {
			return publicaddr.Listening{}, err
		}
		return publicaddr.Listening{Addresses: l.Addresses, Anywhere: l.Anywhere}, nil
	}
}

// setupServer is the bundled server for setup's administrator step, nil
// without one.
func (b *bundledServer) setupServer() adminapi.SetupBundled {
	if b == nil {
		return nil
	}
	return b.mox
}

// mailServer is where people read and send mail on the bundled server, and
// manage their filters when it offers ManageSieve; nil without one.
func (b *bundledServer) mailServer() *config.Server {
	if b == nil {
		return nil
	}
	return &config.Server{IMAP: b.config.IMAP, SMTP: b.config.SMTP, Sieve: b.config.Sieve, Username: config.UsernameEmail}
}

// sieve is the bundled server's ManageSieve server, nil without one or when it
// offers none.
func (b *bundledServer) sieve() *config.Endpoint {
	if b == nil {
		return nil
	}
	return b.config.Sieve
}

// imapHost is the bundled server's IMAP host, "" without one.
func (b *bundledServer) imapHost() string {
	if b == nil {
		return ""
	}
	return b.config.IMAP.Host
}

// invitationDomains is the domains invitations can create mailboxes in: the
// operator file's, and the bundled server's that the access rules let sign in.
func invitationDomains(cfg *config.Config, resolver *discovery.Resolver) func() []string {
	served := bundledDomains(cfg, resolver)
	return func() []string {
		out := cfg.InvitationDomains()
		if served == nil {
			return out
		}
		for _, d := range resolver.BundledDomainList() {
			if cfg.SignInDomainAllowed(d, served(d)) && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
		slices.Sort(out)
		return out
	}
}

// routedElsewhere reports whether a servers entry, the operator file's or the
// admin app's, sends a domain's mail somewhere other than the bundled server:
// such an entry comes before the bundled server's domains.
func routedElsewhere(cfg *config.Config) func(domain string) bool {
	return func(domain string) bool {
		s, ok := cfg.ServerFor(domain)
		if !ok || s.IsDefault {
			return false
		}
		bundled, ok := cfg.Bundled()
		return !ok || !sameMailHost(s.IMAP.Host, bundled.IMAP.Host)
	}
}

// sameMailHost compares host names as the configuration does: without case,
// surrounding space or a trailing dot.
func sameMailHost(a, b string) bool {
	norm := func(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }
	return norm(a) == norm(b)
}
