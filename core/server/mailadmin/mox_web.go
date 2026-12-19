package mailadmin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
)

// The web handlers the install writes in mox's domains.conf: the webmail's,
// named eigenpost, one per admin app host, named eigenpost-admin-<host>, and
// one per domain's own web address, named eigenpost-webmail-<host>. Each
// forwards every path to the webmail or, an admin host's, to the admin app, and
// mox fetches each host's certificate. All are stored names:
// installed mox configurations hold them.
const (
	webmailHandler       = "eigenpost"
	adminHandlerPrefix   = "eigenpost-admin-"
	webmailHandlerPrefix = "eigenpost-webmail-"
)

// dnsDomain is a domain as mox's admin API gives it: its ASCII form, and its
// Unicode form when that differs.
type dnsDomain struct {
	ASCII   string
	Unicode string
}

// name is the domain as mox writes it in its configuration: the Unicode form
// when there is one.
func (d dnsDomain) name() string {
	if d.Unicode != "" {
		return d.Unicode
	}
	return d.ASCII
}

// is reports whether d is host, in either form and any case.
func (d dnsDomain) is(host string) bool {
	return strings.EqualFold(d.ASCII, host) || d.Unicode != "" && strings.EqualFold(d.Unicode, host)
}

// webHandler is the part of a mox web handler Eigenpost reads; the rest is kept
// as mox gave it.
type webHandler struct {
	LogName    string
	Domain     string
	DNSDomain  dnsDomain
	WebForward json.RawMessage
}

// ours reports whether the handler is one Eigenpost writes: the webmail's, an
// admin host's or a domain's web address's.
func (h webHandler) ours() bool {
	return h.LogName == webmailHandler || strings.HasPrefix(h.LogName, adminHandlerPrefix) ||
		strings.HasPrefix(h.LogName, webmailHandlerPrefix)
}

// serves reports whether the handler answers for host.
func (h webHandler) serves(host string) bool {
	return strings.EqualFold(h.Domain, host) || h.DNSDomain.is(host)
}

// SetAdminHosts makes mox's web server serve exactly hosts as the admin
// app's: a handler like another admin host's, or the webmail's when there is
// none, for each new one, first in the list as
// the install puts them, and none for a host no longer listed. Handlers
// Eigenpost didn't write are left as they are. mox saves the change only if
// nothing else changed its configuration meanwhile. An IP address gets no
// handler: mox matches handlers by domain name only, and has no certificate
// to get for an address. A host mox already serves as another site, by a
// handler Eigenpost didn't write or a whole-domain redirect, is refused with
// ErrHostInUse and nothing is saved, as is a new host when mox has no
// webmail handler to copy, with ErrNoWebmailSite.
func (m *Mox) SetAdminHosts(ctx context.Context, hosts []string) error {
	return m.setHosts(ctx, adminHandlerPrefix, hosts)
}

// SetWebmailHosts makes mox's web server serve exactly hosts as domains' own
// web addresses, as SetAdminHosts does the admin app's.
func (m *Mox) SetWebmailHosts(ctx context.Context, hosts []string) error {
	return m.setHosts(ctx, webmailHandlerPrefix, hosts)
}

// setHosts makes mox's web server serve exactly hosts by handlers named
// prefix+host, as SetAdminHosts says.
func (m *Mox) setHosts(ctx context.Context, prefix string, hosts []string) error {
	var old json.RawMessage
	if err := m.call(ctx, "WebserverConfig", nil, &old); err != nil {
		return err
	}
	var conf map[string]json.RawMessage
	if err := json.Unmarshal(old, &conf); err != nil {
		return &ErrUnavailable{Err: errors.New("WebserverConfig: unreadable answer")}
	}
	var handlers []json.RawMessage
	if err := decodeNullable(conf["WebHandlers"], &handlers); err != nil {
		return err
	}
	var redirects [][2]dnsDomain
	if err := decodeNullable(conf["WebDNSDomainRedirects"], &redirects); err != nil {
		return err
	}
	parsed := make([]webHandler, len(handlers))
	for i, raw := range handlers {
		if err := json.Unmarshal(raw, &parsed[i]); err != nil {
			return &ErrUnavailable{Err: errors.New("WebserverConfig: unreadable handler")}
		}
	}
	// A domain whose web address is the webmail's own needs no second handler.
	hosts = slices.DeleteFunc(slices.Clone(hosts), func(host string) bool {
		return prefix == webmailHandlerPrefix && slices.ContainsFunc(parsed, func(h webHandler) bool { return h.LogName == webmailHandler && h.serves(host) })
	})
	for _, host := range hosts {
		if _, err := netip.ParseAddr(host); err == nil {
			continue
		}
		other := slices.ContainsFunc(parsed, func(h webHandler) bool { return !h.ours() && h.serves(host) })
		redirected := slices.ContainsFunc(redirects, func(r [2]dnsDomain) bool { return r[0].is(host) })
		if other || redirected {
			return &ErrHostInUse{Host: host}
		}
	}

	var template, webmail json.RawMessage
	have := map[string]bool{}
	kept := make([]json.RawMessage, 0, len(handlers))
	changed := false
	for i, raw := range handlers {
		h := parsed[i]
		host, ours := strings.CutPrefix(h.LogName, prefix)
		if len(h.WebForward) > 0 && string(h.WebForward) != "null" {
			switch {
			case h.LogName == webmailHandler:
				webmail = h.WebForward
			case ours && template == nil:
				template = h.WebForward
			}
		}
		if ours && !slices.Contains(hosts, host) {
			changed = true
			continue
		}
		if ours {
			have[host] = true
		}
		kept = append(kept, raw)
	}
	if template == nil || prefix == webmailHandlerPrefix && webmail != nil {
		template = webmail
	}
	var added []json.RawMessage
	for _, host := range hosts {
		if _, err := netip.ParseAddr(host); err == nil || have[host] {
			continue
		}
		if template == nil {
			return ErrNoWebmailSite
		}
		raw, err := json.Marshal(map[string]any{
			"LogName": prefix + host, "Domain": host, "PathRegexp": "^/",
			"DontRedirectPlainHTTP": false, "Compress": false,
			"WebStatic": nil, "WebRedirect": nil, "WebForward": template, "WebInternal": nil,
			"Name": "", "DNSDomain": map[string]string{"ASCII": host, "Unicode": ""},
		})
		if err != nil {
			return err
		}
		added = append(added, raw)
	}
	if len(added) == 0 && !changed {
		return nil
	}
	list, err := json.Marshal(append(added, kept...))
	if err != nil {
		return err
	}
	conf["WebHandlers"] = list
	if err := keepRedirects(conf); err != nil {
		return err
	}
	next, err := json.Marshal(conf)
	if err != nil {
		return err
	}
	return m.call(ctx, "WebserverConfigSave", []any{old, json.RawMessage(next)}, nil)
}

// keepRedirects fills in conf's WebDomainRedirects, the whole-domain
// redirects as mox takes them in a save, from WebDNSDomainRedirects, the form
// it gives them out in. mox reads back only the latter, leaving the former
// empty, and saves exactly the redirects a new configuration lists, so
// without this a save would remove them all. The old configuration needs no
// such care: mox compares only its WebDNSDomainRedirects and handlers.
func keepRedirects(conf map[string]json.RawMessage) error {
	var redirects [][2]dnsDomain
	if err := decodeNullable(conf["WebDNSDomainRedirects"], &redirects); err != nil {
		return err
	}
	names := make([][2]string, 0, len(redirects))
	for _, r := range redirects {
		names = append(names, [2]string{r[0].name(), r[1].name()})
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return err
	}
	conf["WebDomainRedirects"] = raw
	return nil
}

// AdminHosts lists the hosts mox's web server serves the admin app at.
func (m *Mox) AdminHosts(ctx context.Context) ([]string, error) {
	var conf struct {
		WebHandlers []webHandler
	}
	if err := m.call(ctx, "WebserverConfig", nil, &conf); err != nil {
		return nil, err
	}
	out := []string{}
	for _, h := range conf.WebHandlers {
		if host, ok := strings.CutPrefix(h.LogName, adminHandlerPrefix); ok {
			out = append(out, host)
		}
	}
	return out, nil
}

// WebHosts lists every host mox's web server answers for, in lower case: the
// webmail's and the admin app's, and the sites, the operator's own web sites
// and whole-domain redirects, which are also listed alone.
func (m *Mox) WebHosts(ctx context.Context) (hosts, sites []string, err error) {
	var conf struct {
		WebHandlers           []webHandler
		WebDNSDomainRedirects [][2]dnsDomain
	}
	if err := m.call(ctx, "WebserverConfig", nil, &conf); err != nil {
		return nil, nil, err
	}
	hosts, sites = []string{}, []string{}
	add := func(host string, site bool) {
		host = strings.ToLower(host)
		if host == "" {
			return
		}
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
		if site && !slices.Contains(sites, host) {
			sites = append(sites, host)
		}
	}
	for _, h := range conf.WebHandlers {
		add(cmp.Or(h.DNSDomain.ASCII, h.Domain), !h.ours())
	}
	for _, r := range conf.WebDNSDomainRedirects {
		add(r[0].ASCII, true)
	}
	return hosts, sites, nil
}
