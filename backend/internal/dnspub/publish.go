package dnspub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/libdns/libdns"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// Publisher publishes the bundled server's records through the DNS provider
// in force. Never libdns SetRecords, which would drop the other TXT at a name:
// publishing appends, and a fix deletes exactly the wrong records first.
type Publisher struct {
	// Connect is the DNS provider in force, nil when none is connected.
	Connect func(ctx context.Context) (Provider, error)
	Server  *mailadmin.Mox
	// Addresses are the server's public addresses; nil for none.
	Addresses func(ctx context.Context) publicaddr.Addresses
	// Resolver is the DNS server (host:port) asked for the SOA of a name no
	// provider reaches; "" for the system's.
	Resolver string
}

// ErrNotNeeded is a record named for a fix that the domain doesn't need.
var ErrNotNeeded = errors.New("dnspub: the domain doesn't need that record")

// DomainStatus is a domain's zone ("" when the token reaches none) and the
// state of each record it needs.
type DomainStatus struct {
	Zone    string   `json:"zone"`
	Records []Status `json:"records"`
}

// connect is the provider in force, or ErrNoProvider.
func (p *Publisher) connect(ctx context.Context) (Provider, error) {
	if p == nil || p.Connect == nil {
		return nil, ErrNoProvider
	}
	prov, err := p.Connect(ctx)
	if err != nil {
		return nil, err
	}
	if prov == nil {
		return nil, ErrNoProvider
	}
	return prov, nil
}

// Connected reports whether a DNS provider is connected.
func (p *Publisher) Connected(ctx context.Context) bool {
	_, err := p.connect(ctx)
	return err == nil
}

// addresses are the server's public addresses, the known ones.
func (p *Publisher) addresses(ctx context.Context) []netip.Addr {
	if p.Addresses == nil {
		return nil
	}
	a := p.Addresses(ctx)
	var out []netip.Addr
	for _, ip := range []netip.Addr{a.IPv4, a.IPv6} {
		if ip.IsValid() {
			out = append(out, ip)
		}
	}
	return out
}

// webHosts are the hosts mox's web server serves, less each site whose host
// already has an address that isn't this server's, or a CNAME: the operator
// points it elsewhere, a private network for one, and it stays theirs.
func (p *Publisher) webHosts(ctx context.Context) ([]string, error) {
	hosts, sites, err := p.Server.WebHosts(ctx)
	if err != nil {
		return nil, err
	}
	ours := p.addresses(ctx)
	if len(sites) == 0 || len(ours) == 0 {
		return hosts, nil
	}
	server := p.Resolver
	if server == "" {
		if server, err = systemResolver(); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(hosts, func(h string) bool {
		return slices.Contains(sites, h) && pointedElsewhere(ctx, server, h, ours)
	}), nil
}

// needed is every record domain needs.
func (p *Publisher) needed(ctx context.Context, domain string, hosts []string) ([]Record, error) {
	lines, err := p.Server.DomainRecords(ctx, domain)
	if err != nil {
		return nil, err
	}
	return Needed(domain, Lines(lines), hosts, p.addresses(ctx)), nil
}

// zoneRecords reads a zone's records once per zone.
type zoneRecords struct {
	prov Provider
	read map[string][]libdns.Record
}

func (z *zoneRecords) get(ctx context.Context, zone string) ([]libdns.Record, error) {
	if list, ok := z.read[zone]; ok {
		return list, nil
	}
	list, err := z.prov.GetRecords(ctx, zone)
	if err != nil {
		return nil, fmt.Errorf("dnspub: read the zone %s: %w", zone, err)
	}
	z.read[zone] = list
	return list, nil
}

// states is each of needed's state.
func (z *zoneRecords) states(ctx context.Context, needed []Record) ([]Status, error) {
	out := make([]Status, 0, len(needed))
	for _, need := range needed {
		zone, err := z.prov.Zone(ctx, need.Name)
		if err != nil {
			return nil, fmt.Errorf("dnspub: find the zone of %s: %w", need.Name, err)
		}
		if zone == "" {
			out = append(out, Status{Name: need.Name, Type: need.Type, Value: need.Value, State: StateManual, Found: []string{}})
			continue
		}
		list, err := z.get(ctx, zone)
		if err != nil {
			return nil, err
		}
		at := make([]Record, 0, len(list))
		for _, rec := range list {
			// Another needed record at the name is never this one's wrong one.
			if r := fromZone(rec, zone); r == need || !slices.Contains(needed, r) {
				at = append(at, r)
			}
		}
		out = append(out, StateOf(need, at))
	}
	return out, nil
}

func (p *Publisher) open(ctx context.Context) (*zoneRecords, error) {
	prov, err := p.connect(ctx)
	if err != nil {
		return nil, err
	}
	return &zoneRecords{prov: prov, read: map[string][]libdns.Record{}}, nil
}

// Domain is domain's records and their state, from the provider's zone.
func (p *Publisher) Domain(ctx context.Context, domain string) (DomainStatus, error) {
	z, err := p.open(ctx)
	if err != nil {
		return DomainStatus{}, err
	}
	hosts, err := p.webHosts(ctx)
	if err != nil {
		return DomainStatus{}, err
	}
	needed, err := p.needed(ctx, domain, hosts)
	if err != nil {
		return DomainStatus{}, err
	}
	states, err := z.states(ctx, needed)
	if err != nil {
		return DomainStatus{}, err
	}
	zone, err := z.prov.Zone(ctx, domain)
	if err != nil {
		return DomainStatus{}, err
	}
	return DomainStatus{Zone: zone, Records: states}, nil
}

// PublishMissing publishes each record the domain needs that is missing,
// and says how many it published.
func (p *Publisher) PublishMissing(ctx context.Context, domain string) (DomainStatus, int, error) {
	return p.change(ctx, domain, func(s Status) bool { return s.State == StateMissing }, "", "")
}

// Fix publishes the record named by name and type when it is missing or
// wrong, deleting exactly the wrong values at its name first; with both ""
// every missing and wrong one. A record the domain doesn't need is
// ErrNotNeeded.
func (p *Publisher) Fix(ctx context.Context, domain, name, typ string) (DomainStatus, int, error) {
	name = normalName(name)
	return p.change(ctx, domain, func(s Status) bool {
		return (s.State == StateMissing || s.State == StateWrong) && (name == "" && typ == "" || s.Name == name && s.Type == typ)
	}, name, typ)
}

// change acts on each record which picks, then answers the states again. It
// goes on past a record that fails, returning the first error.
// A name or type given must be one the domain needs.
func (p *Publisher) change(ctx context.Context, domain string, which func(Status) bool, name, typ string) (DomainStatus, int, error) {
	z, err := p.open(ctx)
	if err != nil {
		return DomainStatus{}, 0, err
	}
	hosts, err := p.webHosts(ctx)
	if err != nil {
		return DomainStatus{}, 0, err
	}
	needed, err := p.needed(ctx, domain, hosts)
	if err != nil {
		return DomainStatus{}, 0, err
	}
	if (name != "" || typ != "") && !slices.ContainsFunc(needed, func(r Record) bool { return r.Name == name && r.Type == typ }) {
		return DomainStatus{}, 0, ErrNotNeeded
	}
	states, err := z.states(ctx, needed)
	if err != nil {
		return DomainStatus{}, 0, err
	}
	// Addresses first: a DNS server may refuse an MX or SRV naming a host
	// in its zone that has none.
	order := slices.Clone(states)
	slices.SortStableFunc(order, func(a, b Status) int { return cmp.Compare(notAddress(a), notAddress(b)) })
	changed, first := 0, error(nil)
	for _, s := range order {
		if !which(s) {
			continue
		}
		if err := z.apply(ctx, s, needed); err != nil {
			first = cmp.Or(first, err)
			continue
		}
		changed++
	}
	// Read again: the answer is what the zone holds now.
	z.read = map[string][]libdns.Record{}
	states, err = z.states(ctx, needed)
	if err != nil {
		return DomainStatus{}, changed, cmp.Or(first, err)
	}
	zone, err := z.prov.Zone(ctx, domain)
	if err != nil {
		return DomainStatus{}, changed, cmp.Or(first, err)
	}
	return DomainStatus{Zone: zone, Records: states}, changed, first
}

func notAddress(s Status) int {
	if s.Type == "A" || s.Type == "AAAA" {
		return 0
	}
	return 1
}

// apply deletes the wrong records at s's name, never one of needed, and adds
// the needed one when it isn't there.
func (z *zoneRecords) apply(ctx context.Context, s Status, needed []Record) error {
	need := s.record()
	zone, err := z.prov.Zone(ctx, need.Name)
	if err != nil {
		return err
	}
	list, err := z.get(ctx, zone)
	if err != nil {
		return err
	}
	if wrong := wrongOnes(need, needed, list, zone); len(wrong) > 0 {
		if _, err := z.prov.DeleteRecords(ctx, zone, wrong); err != nil {
			return fmt.Errorf("dnspub: delete the wrong %s at %s: %w", need.Type, need.Name, err)
		}
	}
	if slices.ContainsFunc(list, func(rec libdns.Record) bool { return fromZone(rec, zone) == need }) {
		return nil
	}
	rec, err := toZone(need, zone)
	if err != nil {
		return fmt.Errorf("dnspub: %s at %s: %w", need.Type, need.Name, err)
	}
	if _, err := z.prov.AppendRecords(ctx, zone, []libdns.Record{rec}); err != nil {
		return fmt.Errorf("dnspub: add the %s at %s: %w", need.Type, need.Name, err)
	}
	return nil
}

// Group is what publishing did for one domain, or for the hosts under no
// domain (Name ""), and the first failure.
type Group struct {
	Name      string
	Status    DomainStatus
	Published int
	Err       error
}

// PublishAll publishes every missing record of every domain, then the
// addresses of the hosts under none of them. A domain that fails doesn't stop
// the others.
func (p *Publisher) PublishAll(ctx context.Context) ([]Group, error) {
	z, err := p.open(ctx)
	if err != nil {
		return nil, err
	}
	domains, err := p.Server.Domains(ctx)
	if err != nil {
		return nil, err
	}
	var out []Group
	names := make([]string, 0, len(domains))
	for _, d := range domains {
		names = append(names, normalName(d.Name))
		status, n, err := p.PublishMissing(ctx, d.Name)
		out = append(out, Group{Name: d.Name, Status: status, Published: n, Err: err})
	}
	hosts, err := p.webHosts(ctx)
	if err != nil {
		return out, err
	}
	needed := p.looseAddresses(ctx, names, hosts)
	if len(needed) == 0 {
		return out, nil
	}
	g := Group{}
	states, err := z.states(ctx, needed)
	if err != nil {
		return append(out, Group{Err: err}), nil
	}
	for _, s := range states {
		if s.State != StateMissing {
			continue
		}
		if err := z.apply(ctx, s, needed); err != nil {
			g.Err = cmp.Or(g.Err, err)
			continue
		}
		g.Published++
	}
	z.read = map[string][]libdns.Record{}
	if g.Status.Records, err = z.states(ctx, needed); err != nil {
		g.Err = cmp.Or(g.Err, err)
	}
	return append(out, g), nil
}

// looseAddresses are the addresses of the hosts under none of domains: of
// hosts, and of the hosts the domains' MX records point at.
func (p *Publisher) looseAddresses(ctx context.Context, domains, hosts []string) []Record {
	hosts = slices.Clone(hosts)
	for _, d := range domains {
		if lines, err := p.Server.DomainRecords(ctx, d); err == nil {
			hosts = append(hosts, MailHosts(Needed(d, Lines(lines), nil, nil))...)
		}
	}
	var needed []Record
	for _, h := range hosts {
		h = normalName(h)
		if slices.ContainsFunc(domains, func(d string) bool { return under(h, d) }) {
			continue
		}
		for _, ip := range p.addresses(ctx) {
			if r := Address(h, ip); !slices.Contains(needed, r) {
				needed = append(needed, r)
			}
		}
	}
	return needed
}

// DeleteDKIM deletes the TXT records at a removed key's selector, which are
// all Eigenpost's. Without a provider, or with the name in no zone it
// reaches, there is nothing to do.
func (p *Publisher) DeleteDKIM(ctx context.Context, domain, selector string) error {
	z, err := p.open(ctx)
	if errors.Is(err, ErrNoProvider) {
		return nil
	}
	if err != nil {
		return err
	}
	name := normalName(selector + "._domainkey." + domain)
	zone, err := z.prov.Zone(ctx, name)
	if zone == "" || err != nil {
		return err
	}
	list, err := z.get(ctx, zone)
	if err != nil {
		return err
	}
	var gone []libdns.Record
	for _, rec := range list {
		if r := fromZone(rec, zone); r.Name == name && r.Type == "TXT" {
			gone = append(gone, rec)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	if _, err := z.prov.DeleteRecords(ctx, zone, gone); err != nil {
		return fmt.Errorf("dnspub: delete the DKIM record at %s: %w", name, err)
	}
	return nil
}
