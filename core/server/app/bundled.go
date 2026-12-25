package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/changes"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/discovery"
	"github.com/eigenpost/eigenpost/core/server/identity"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/secrets"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Bundled is the mail server installed beside Eigenpost, when the operator
// file names one.
type Bundled struct {
	Config config.Bundled
	Mox    *mailadmin.Mox // nil outside the admin, which alone has the administrator password
	// Client is what the service at hand reaches it with: Mox in the admin, else a
	// client with the service's own key, which UseKeys sets up.
	Client *mailadmin.Mox
	// authKey is auth's key, and webmailKey the webmail's; the admin keeps both, the
	// others have theirs alone.
	authKey, webmailKey *mailKey
	// identity is its identity service as Eigenpost's client, and mail the
	// system mail it makes; nil without the service.
	identity *identity.Client
	mail     *ServerMail
}

// NewBundled returns the operator file's bundled server, nil when it names none.
func NewBundled(cfg *config.Config) (*Bundled, error) {
	b, ok := cfg.Bundled()
	if !ok {
		return nil, nil
	}
	mox, err := mailadmin.NewMox(b.AdminURL, string(b.AdminPassword))
	if err != nil {
		return nil, fmt.Errorf("bundled server: %w", err)
	}
	return &Bundled{Config: b, Mox: mox, Client: mox}, nil
}

// UseKeys has auth and the webmail sign in with a key of their own, which can do
// no more than the service needs, and the admin make both. It needs UseDatabase
// before the first call.
func (b *Bundled) UseKeys(service Service, keyring *secrets.Keyring) error {
	if b == nil {
		return nil
	}
	webmail := &mailKey{column: WebmailKeyColumn, url: b.Config.AdminURL, keyring: keyring}
	authOwn := &mailKey{column: AuthKeyColumn, url: b.Config.AdminURL, keyring: keyring}
	own := webmail
	switch service {
	case Admin:
		webmail.make, authOwn.make = b.Mox.NewWebmailKey, b.Mox.NewAuthKey
		b.webmailKey, b.authKey = webmail, authOwn
		return nil
	case Auth:
		own, b.authKey = authOwn, authOwn
	default:
		b.webmailKey = webmail
	}
	b.Mox = nil
	var err error
	if b.Client, err = mailadmin.NewLimited(b.Config.AdminURL, own.another); err != nil {
		return fmt.Errorf("bundled server: %w", err)
	}
	return nil
}

// UseDatabase keeps the services' keys in db. In the admin, keys the mail server
// takes are seen to at each start and whenever another service asks.
func (b *Bundled) UseDatabase(db *pgxpool.Pool, notices *changes.Notices) {
	if b == nil {
		return
	}
	for _, k := range []*mailKey{b.webmailKey, b.authKey} {
		if k != nil {
			k.pool, k.notices = db, notices
		}
	}
	if b.Mox != nil {
		notices.On(changes.MailKey, func(ctx context.Context, _ string) error {
			return errors.Join(b.webmailKey.check(ctx), b.authKey.check(ctx))
		})
	}
}

// UseServerMail has the bundled server make Eigenpost's own mail when it has
// its identity service: in the brands brandsOf gives, by domain and address.
func (b *Bundled) UseServerMail(cfg *config.Config, brandsOf func() map[string]*config.Brand, logger *slog.Logger) {
	if b == nil || b.identity == nil {
		return
	}
	b.mail = &ServerMail{client: b.identity, cfg: cfg, brandsOf: brandsOf, imapHost: b.Config.IMAP.Host, logger: logger}
}

// ResolverOptions routes the bundled server's domains to it; none without one.
func (b *Bundled) ResolverOptions() []discovery.Option {
	if b == nil {
		return nil
	}
	return []discovery.Option{discovery.WithBundledDomains(func(ctx context.Context) ([]string, error) {
		domains, err := b.Client.Domains(ctx)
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

// FirstRefresh reads the bundled server's domains before anyone signs in, so
// their addresses don't go to discovery in the meantime. A failure is logged:
// the regular readings try again.
func (b *Bundled) FirstRefresh(resolver *discovery.Resolver, logger *slog.Logger) {
	if b == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := resolver.Refresh(ctx); err != nil {
		logger.Warn("bundled mail server not answering; its domains are routed once it does", "error", err)
		return
	}
	logger.Info("bundled mail server", "admin", b.Config.AdminURL, "domains", len(resolver.BundledDomainList()))
}

// RefreshDomains reads the bundled server's domains again after a change made
// through Eigenpost, and has the other services read them too.
func RefreshDomains(resolver *discovery.Resolver, notices *changes.Notices) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		notices.Announce(ctx, changes.Domains, "")
		return resolver.Refresh(ctx)
	}
}

// RelaxDKIM has every domain on the bundled server sign DKIM in relaxed mode:
// mox made a domain's first keys in simple mode, which breaks when a receiver
// such as Microsoft rewraps headers. A failure is only logged; the next start
// tries again.
func (b *Bundled) RelaxDKIM(ctx context.Context, logger *slog.Logger) {
	if b == nil {
		return
	}
	changed, err := b.Mox.RelaxDKIMEverywhere(ctx)
	for _, domain := range changed {
		logger.Info("DKIM now signs in relaxed mode", "domain", domain)
	}
	if err != nil {
		logger.Warn("could not have every domain sign DKIM in relaxed mode", "error", err)
	}
}

// KeepHistory has every mailbox on the bundled server keep its delivery
// history, for those that keep none, such as mailboxes made before Eigenpost
// did this or outside it. A failure is only logged: the history is missing
// meanwhile, and the next start tries again.
func (b *Bundled) KeepHistory(ctx context.Context, logger *slog.Logger) {
	if b == nil {
		return
	}
	if err := b.Mox.KeepHistoryEverywhere(ctx); err != nil {
		logger.Warn("could not have every mailbox keep its delivery history", "error", err)
	}
}

// AuthOptions lets invitations and password changes on the bundled server's
// domains go through it; none without one.
func (b *Bundled) AuthOptions(resolver *discovery.Resolver) []auth.ServiceOption {
	if b == nil {
		return nil
	}
	return []auth.ServiceOption{auth.WithBundled(b.Config.IMAP.Host, b.Config.Sieve != nil, func(domain string) auth.BundledServer {
		if !resolver.ServesBundled(domain) {
			return nil
		}
		return b.Client
	})}
}

// DomainSender sends mail about the bundled server's mailboxes from each
// domain's own noreply; nil without one.
func (b *Bundled) DomainSender() *domainSender {
	if b == nil {
		return nil
	}
	return newDomainSender(b.Client, b.Config.SMTP)
}

// server is the bundled server's administration client, nil without one.
func (b *Bundled) Server() *mailadmin.Mox {
	if b == nil {
		return nil
	}
	return b.Mox
}

// SecondFactorRequired reports whether an address's domain on the bundled
// server requires a second factor; nil without one. A domain the server
// doesn't serve requires none.
func (b *Bundled) SecondFactorRequired() func(ctx context.Context, address string) (bool, error) {
	if b == nil {
		return nil
	}
	return func(ctx context.Context, address string) (bool, error) {
		_, domain, ok := strings.Cut(address, "@")
		if !ok {
			return false, nil
		}
		conf, err := b.Client.DomainConfig(ctx, strings.ToLower(domain))
		if errors.Is(err, mailadmin.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return conf.SecondFactorRequired, nil
	}
}

// MailServer is where people read and send mail on the bundled server, and
// manage their filters when it offers ManageSieve; nil without one.
func (b *Bundled) MailServer() *config.Server {
	if b == nil {
		return nil
	}
	return &config.Server{IMAP: b.Config.IMAP, SMTP: b.Config.SMTP, Sieve: b.Config.Sieve, Username: config.UsernameEmail}
}

// sieve is the bundled server's ManageSieve server, nil without one or when it
// offers none.
func (b *Bundled) Sieve() *config.Endpoint {
	if b == nil {
		return nil
	}
	return b.Config.Sieve
}

// IMAPHost is the bundled server's IMAP host, "" without one.
func (b *Bundled) IMAPHost() string {
	if b == nil {
		return ""
	}
	return b.Config.IMAP.Host
}

// InvitationDomains is the domains invitations can create mailboxes in: the
// operator file's, and the bundled server's that the access rules let sign in.
func InvitationDomains(cfg *config.Config, resolver *discovery.Resolver) func() []string {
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

// RoutedElsewhere reports whether a servers entry, the operator file's or the
// admin app's, sends a domain's mail somewhere other than the bundled server:
// such an entry comes before the bundled server's domains.
func RoutedElsewhere(cfg *config.Config) func(domain string) bool {
	return func(domain string) bool {
		s, ok := cfg.ServerFor(domain)
		if !ok || s.IsDefault {
			return false
		}
		bundled, ok := cfg.Bundled()
		return !ok || !SameMailHost(s.IMAP.Host, bundled.IMAP.Host)
	}
}

// SameMailHost compares host names as the configuration does: without case,
// surrounding space or a trailing dot.
func SameMailHost(a, b string) bool {
	norm := func(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }
	return norm(a) == norm(b)
}
