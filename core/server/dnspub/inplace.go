package dnspub

import (
	"context"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/miekg/dns"
)

const (
	// lookupTimeout bounds one record's lookup.
	lookupTimeout = 5 * time.Second
	// parallelLookups is how many lookups run at once.
	parallelLookups = 8
)

// ZoneState is a zone, how many of the records the server needs are in it,
// and how many of those a plain DNS lookup finds at their value.
type ZoneState struct {
	Zone    string `json:"zone"`
	Records int    `json:"records"`
	InPlace int    `json:"inPlace"`
}

// ZoneStates is each zone of Zones, sorted, with how many of its records
// are in place, looked up through p.Resolver as anyone on the internet
// would, with or without a provider.
func (p *Publisher) ZoneStates(ctx context.Context) ([]ZoneState, error) {
	byZone, err := p.byZone(ctx)
	if err != nil {
		return nil, err
	}
	server := p.Resolver
	if server == "" {
		if server, err = systemResolver(); err != nil {
			return nil, err
		}
	}
	out := make([]ZoneState, 0, len(byZone))
	for _, z := range slices.Sorted(maps.Keys(byZone)) {
		out = append(out, ZoneState{Zone: z, Records: len(byZone[z]), InPlace: inPlace(ctx, server, byZone[z])})
	}
	return out, nil
}

// States is each record the server needs and its state. As LookupHosts, it asks the zones' own name servers.
func (p *Publisher) States(ctx context.Context) ([]Status, error) {
	byZone, err := p.byZone(ctx)
	if err != nil {
		return nil, err
	}
	server := p.Resolver
	if server == "" {
		if server, err = systemResolver(); err != nil {
			return nil, err
		}
	}
	var needed []Record
	serversOf := map[string][]string{}
	for _, z := range slices.Sorted(maps.Keys(byZone)) {
		// nameServers starts above the name it is given.
		servers := nameServers(ctx, server, "x."+z)
		for _, r := range byZone[z] {
			needed = append(needed, r)
			serversOf[r.Name] = servers
		}
	}
	out := make([]Status, len(needed))
	var wg sync.WaitGroup
	slots := make(chan struct{}, parallelLookups)
	for i, need := range needed {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			// Another needed record at the name is never this one's wrong one.
			at := slices.DeleteFunc(authoritative(ctx, serversOf[need.Name], server, need), func(r Record) bool { return r != need && slices.Contains(needed, r) })
			out[i] = StateOf(need, at)
		})
	}
	wg.Wait()
	return out, nil
}

// inPlace is how many of recs server answers at their value.
func inPlace(ctx context.Context, server string, recs []Record) int {
	var n atomic.Int64
	var wg sync.WaitGroup
	slots := make(chan struct{}, parallelLookups)
	for _, r := range recs {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			if found(ctx, server, r) {
				n.Add(1)
			}
		})
	}
	wg.Wait()
	return int(n.Load())
}

// lookup is server's answer for name and typ, over TCP when it doesn't fit.
func lookup(ctx context.Context, server, name string, typ uint16) ([]dns.RR, error) {
	in, err := exchange(ctx, server, name, typ)
	if err != nil {
		return nil, err
	}
	return in.Answer, nil
}

func exchange(ctx context.Context, server, name string, typ uint16) (*dns.Msg, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(name), typ)
	q.SetEdns0(4096, false)
	var c dns.Client
	in, _, err := c.ExchangeContext(ctx, q, server)
	if err == nil && in.Truncated {
		c.Net = "tcp"
		in, _, err = c.ExchangeContext(ctx, q, server)
	}
	return in, err
}

// pointedElsewhere reports whether server answers host with a CNAME, or with
// an address that isn't one of ours. A lookup that fails says no.
func pointedElsewhere(ctx context.Context, server, host string, ours []netip.Addr) bool {
	for _, typ := range []uint16{dns.TypeA, dns.TypeAAAA} {
		answer, err := lookup(ctx, server, host, typ)
		if err != nil {
			continue
		}
		for _, rr := range answer {
			if normalName(rr.Header().Name) != normalName(host) {
				continue
			}
			var ip netip.Addr
			switch rr := rr.(type) {
			case *dns.CNAME:
				return true
			case *dns.A:
				ip, _ = netip.AddrFromSlice(rr.A)
			case *dns.AAAA:
				ip, _ = netip.AddrFromSlice(rr.AAAA)
			default:
				continue
			}
			if !slices.Contains(ours, ip.Unmap()) {
				return true
			}
		}
	}
	return false
}

// found reports whether server answers r's value at its name.
func found(ctx context.Context, server string, r Record) bool {
	return slices.Contains(answered(ctx, server, r), r)
}

// answered is what server answers for r's name and type. A lookup that fails finds nothing, as it would for
// anyone else.
func answered(ctx context.Context, server string, r Record) []Record {
	answer, err := lookup(ctx, server, r.Name, dns.StringToType[r.Type])
	if err != nil {
		return nil
	}
	return recordsAt(r, answer)
}

// authoritative is answered by the name's own servers, by resolver when they are out of reach from here.
func authoritative(ctx context.Context, servers []string, resolver string, r Record) []Record {
	if r.Type == "A" || r.Type == "AAAA" {
		at, err := lookupHost(ctx, resolver, r.Name, r.Type)
		if err != nil {
			return nil
		}
		return at
	}
	in, err := askAny(ctx, servers, r.Name, dns.StringToType[r.Type])
	if err != nil {
		return answered(ctx, resolver, r)
	}
	return recordsAt(r, in.Answer)
}

// recordsAt are the records of r's name and type in answer.
func recordsAt(r Record, answer []dns.RR) []Record {
	var out []Record
	for _, rr := range answer {
		h := rr.Header()
		if dns.TypeToString[h.Rrtype] != r.Type || normalName(h.Name) != r.Name {
			continue
		}
		value := strings.TrimPrefix(rr.String(), h.String())
		if txt, ok := rr.(*dns.TXT); ok {
			value = strings.Join(txt.Txt, "")
		}
		out = append(out, Record{Name: r.Name, Type: r.Type, Value: normalValue(r.Type, value)})
	}
	return out
}

// Reverse is the names an address leads back to, from the address's own name servers: the system's lookup
// answers this machine's own addresses with its host name.
func Reverse(ctx context.Context, ip netip.Addr) ([]string, error) {
	server, err := systemResolver()
	if err != nil {
		return nil, err
	}
	name, err := dns.ReverseAddr(ip.String())
	if err != nil {
		return nil, err
	}
	var answer []dns.RR
	in, err := askAny(ctx, nameServers(ctx, server, name), name, dns.TypePTR)
	if err == nil {
		answer = in.Answer
	}
	// Out of reach from here, or an alias to a customer's own zone: the resolver follows it.
	if err != nil || slices.ContainsFunc(answer, func(rr dns.RR) bool { return rr.Header().Rrtype == dns.TypeCNAME }) {
		if answer, err = lookup(ctx, server, name, dns.TypePTR); err != nil {
			return nil, err
		}
	}
	var out []string
	for _, rr := range answer {
		if ptr, ok := rr.(*dns.PTR); ok {
			out = append(out, normalName(ptr.Ptr))
		}
	}
	return out, nil
}
