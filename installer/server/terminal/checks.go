package terminal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/eigenpost/core/server/dnspub"
	"github.com/eigenpost/eigenpost/core/server/publicaddr"
	"github.com/eigenpost/eigenpost/installer/server/answers"
	"github.com/eigenpost/eigenpost/installer/server/host"
)

// check is one thing outside Eigenpost that mail or the web needs.
type check struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	// At is where it is fixed, when it isn't right: often a place only a person can sign in to.
	At string `json:"fixAt,omitempty"`
}

const (
	atDNS     = "DNS provider"
	atHosting = "hosting provider"
	atServer  = "this server"
)

// checksTimeout is generous for the one slow part, a certificate that is ordered at the first visit.
const checksTimeout = time.Minute

// outside puts what is left to do outside this server into the report.
func (r *Report) outside(ctx context.Context, h *host.Host, a answers.Answers) {
	r.Records, r.Checks = outside(ctx, h, a)
	if len(r.Records) == 0 {
		return
	}
	// The pattern is a good one, the only thing Glob can object to.
	r.ZoneFiles, _ = filepath.Glob(filepath.Join(h.Dir, "dns", "*.zone"))
}

// outside checks what an install needs beyond its own services, and answers the DNS records that aren't there.
func outside(ctx context.Context, h *host.Host, a answers.Answers) (records []dnspub.Status, checks []check) {
	ctx, cancel := context.WithTimeout(ctx, checksTimeout)
	defer cancel()
	own, err := host.OwnAddresses()
	if err != nil {
		return nil, []check{{Name: "address", Message: err.Error(), At: atServer}}
	}
	hosts := a.Hosts()
	all, err := h.Setting("EIGENPOST_ADMIN_HOSTS")
	if err != nil {
		return nil, []check{{Name: "names", Message: err.Error(), At: atServer}}
	}
	for host := range strings.SplitSeq(all, ",") {
		if host != "" && a.AdminHost != "" && !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	client, err := answers.HTTPClient(os.Getenv("EIGENPOST_EXTRA_CA"))
	if err != nil {
		return nil, []check{{Name: "https", Message: err.Error(), At: atServer}}
	}
	// The address the web server here listens on.
	at := own[0].String()
	if listens, err := h.Setting("EIGENPOST_IPS"); err == nil && listens != "" {
		at = strings.Fields(listens)[0]
	}
	needed := a.Needed(own, hosts[len(a.Hosts()):]...)
	addresses, err := dnspub.LookupHosts(ctx, needed)
	if err != nil {
		checks = append(checks, check{Name: "dns", Message: "Could not look up the names: " + err.Error(), At: atServer})
	}

	var mu sync.Mutex
	add := func(c check) {
		mu.Lock()
		defer mu.Unlock()
		checks = append(checks, c)
	}
	var wg sync.WaitGroup
	for _, name := range hosts {
		// Only where the name leads here: elsewhere the server's certificate could not be had, and trying uses
		// up the certificate authority's few tries.
		if !answers.Lead([]string{name}, addresses) {
			continue
		}
		wg.Go(func() { add(httpsCheck(ctx, client, at, name)) })
	}
	if a.Kind == answers.KindMail {
		wg.Go(func() { add(port25(ctx)) })
		for _, r := range needed {
			// A private address has no reverse DNS for others to see.
			if ip, err := netip.ParseAddr(r.Value); err == nil && r.Name == a.MailHost && publicaddr.Public(ip) {
				wg.Go(func() { add(reverse(ctx, ip, a.MailHost)) })
			}
		}
		wg.Go(func() {
			all, err := h.DNSRecords(ctx)
			if err != nil {
				add(check{Name: "dns", Message: err.Error(), At: atServer})
				return
			}
			mu.Lock()
			defer mu.Unlock()
			records = slices.DeleteFunc(all, func(s dnspub.Status) bool { return s.State == dnspub.StatePublished })
			checks = append(checks, recordsCheck(len(all), len(records)))
		})
	} else if err == nil {
		for _, s := range addresses {
			if s.State != dnspub.StatePublished && !answers.Lead([]string{s.Name}, addresses) {
				records = append(records, s)
			}
		}
		checks = append(checks, recordsCheck(len(addresses), len(records)))
	}
	wg.Wait()
	slices.SortStableFunc(checks, func(x, y check) int { return strings.Compare(x.Name+x.Message, y.Name+y.Message) })
	return records, checks
}

func recordsCheck(all, unset int) check {
	if unset == 0 {
		return check{Name: "dns", OK: true, Message: "DNS records: all set"}
	}
	return check{Name: "dns", Message: fmt.Sprintf("DNS records: %d of %d not set", unset, all), At: atDNS}
}

// httpsCheck asks for name on this server itself: the system may know the name by another address.
func httpsCheck(ctx context.Context, client *http.Client, at, name string) check {
	transport := client.Transport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, net.JoinHostPort(at, "443"))
	}
	// The first visit has the certificate ordered while it waits.
	transport.TLSHandshakeTimeout = 0
	c := check{Name: "https", At: atServer}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+name+"/healthz", nil)
	if err == nil {
		var res *http.Response
		if res, err = (&http.Client{Transport: transport}).Do(req); err == nil {
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				err = errors.New("answered " + res.Status)
			}
		}
	}
	if err != nil {
		c.Message = fmt.Sprintf("https://%s: %v", name, err)
		return c
	}
	return check{Name: "https", OK: true, Message: "https://" + name + ": answers, with its certificate"}
}

// port25 reaches a big mail server as the mail server here will.
func port25(ctx context.Context) check {
	at := os.Getenv("EIGENPOST_PORT25_CHECK")
	if at == "" {
		at = "gmail-smtp-in.l.google.com"
	}
	if _, _, err := net.SplitHostPort(at); err != nil {
		at = net.JoinHostPort(at, "25")
	}
	blocked := check{Name: "port25", At: atHosting,
		Message: "Outgoing port 25: blocked. Mail to other servers waits until your hosting provider opens it"}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp4", at)
	if err != nil {
		return blocked
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return blocked
		}
	}
	if greeting, err := bufio.NewReader(conn).ReadString('\n'); err != nil || !strings.HasPrefix(greeting, "220") {
		return blocked
	}
	return check{Name: "port25", OK: true, Message: "Outgoing port 25: open"}
}

func reverse(ctx context.Context, ip netip.Addr, mailHost string) check {
	c := check{Name: "reverseDNS", At: atHosting}
	names, err := dnspub.Reverse(ctx, ip)
	switch {
	case err != nil:
		c.Message = fmt.Sprintf("Reverse DNS of %s: could not be looked up: %v", ip, err)
	case slices.Contains(names, mailHost):
		return check{Name: "reverseDNS", OK: true, Message: fmt.Sprintf("Reverse DNS of %s: %s", ip, mailHost)}
	case len(names) == 0:
		c.Message = fmt.Sprintf("Reverse DNS of %s: none. Set it to %s at your hosting provider, or other servers may refuse mail", ip, mailHost)
	default:
		c.Message = fmt.Sprintf("Reverse DNS of %s: %s. Set it to %s at your hosting provider, or other servers may refuse mail", ip, strings.Join(names, ", "), mailHost)
	}
	return c
}
