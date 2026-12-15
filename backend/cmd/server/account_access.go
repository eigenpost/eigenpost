package main

import (
	"log/slog"
	"os"
	"strings"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/auth"
	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/mailadmin"
)

// adapters makes one adapter per mail server. A new kind of server is a new
// case here and nothing else.
type adapters struct {
	mu     sync.Mutex
	byAddr map[string]auth.MailAdmin
}

func (a *adapters) forManage(m *config.Manage) auth.MailAdmin {
	a.mu.Lock()
	defer a.mu.Unlock()
	if adapter, ok := a.byAddr[m.URL]; ok {
		return adapter
	}
	var adapter auth.MailAdmin
	switch m.Type {
	case config.AdapterStalwart:
		adapter = mailadmin.NewStalwart(m.URL)
	default:
		// The configuration refuses any other type at start-up.
		return nil
	}
	a.byAddr[m.URL] = adapter
	return adapter
}

// accountAccessOptions connects the auth service to what the operator configured:
// each domain's adapter and address, the invitations key, and the system mailbox.
// brandFor gives the brand of the person signing in with an address (theirs,
// else their domain's), from the brands in the admin app; mailer sends
// Eigenpost's own mail.
func accountAccessOptions(cfg *config.Config, logger *slog.Logger, brandFor func(address string) *config.Brand, mailer *systemMailer) []auth.ServiceOption {
	all := &adapters{byAddr: map[string]auth.MailAdmin{}}
	opts := []auth.ServiceOption{
		auth.WithSignInAddresses(cfg.SignInAt),
		auth.WithSignInAlsoAt(cfg.SignInAlsoAt),
		auth.WithMailAdmin(func(domain string) auth.MailAdmin {
			server, ok := cfg.ServerFor(domain)
			if !ok || server.Manage == nil {
				return nil
			}
			return all.forManage(server.Manage)
		}),
	}
	if key, err := mailAdminKey(); err != nil {
		logger.Error("could not read the mail server key; invitations are off", "error", err)
	} else if key != "" {
		opts = append(opts, auth.WithInvitations(key, func(domain string) auth.MailAdmin {
			server, ok := cfg.ServerFor(domain)
			if !ok || server.Manage == nil || !server.Manage.Invitations {
				return nil
			}
			return all.forManage(server.Manage)
		}))
	}
	opts = append(opts, auth.WithSystemMail(mailer, cfg.WebmailFor))
	opts = append(opts, auth.WithBrandLanguage(func(address string) string {
		if b := brandFor(address); b != nil {
			return b.Language
		}
		return ""
	}))
	return opts
}

// mailAdminKey is the key invitations create mailboxes with, from
// EIGENPOST_MAIL_ADMIN_KEY or the file EIGENPOST_MAIL_ADMIN_KEY_FILE names; "" for none.
func mailAdminKey() (string, error) {
	if path := os.Getenv("EIGENPOST_MAIL_ADMIN_KEY_FILE"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	}
	return os.Getenv("EIGENPOST_MAIL_ADMIN_KEY"), nil
}

// mailLook is what a brand changes in system mail. webmail is the address the
// mail's links use; its /brand/icon/ serves the brand's app icon to mail apps.
func mailLook(b *config.Brand, webmail string) auth.MailLook {
	if b == nil {
		return auth.MailLook{}
	}
	look := auth.MailLook{Name: b.Name, Radius: b.Radius, CardRadius: b.Radius}
	// Only https: mail apps load nothing else, and the bundled server refuses it.
	if icon := webmail + b.IconURL(); b.IconURL() != "" && strings.HasPrefix(icon, "https://") && len(icon) <= 300 {
		look.Icon = icon
	}
	if b.Light != nil {
		look.ButtonColour, look.ButtonText = b.Light.Brand, b.Light.Foreground
	}
	if b.Dark != nil {
		look.DarkButton, look.DarkButtonText = b.Dark.Brand, b.Dark.Foreground
	}
	if s := b.SurfacesLight; s != nil {
		look.LightPage, look.LightCard, look.LightBorder = s.Background, s.Card, s.Border
	}
	if s := b.Surfaces; s != nil {
		look.DarkPage, look.DarkCard, look.DarkBorder = s.Background, s.Card, s.Border
		look.DarkText, look.DarkLead, look.DarkMuted, look.DarkCode = s.Foreground, s.Foreground, s.MutedForeground, s.Muted
	}
	return look
}
