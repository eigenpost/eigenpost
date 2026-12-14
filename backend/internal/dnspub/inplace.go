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
	if err != nil {
		return nil, err
	}
	return in.Answer, nil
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

// found reports whether server answers r's value at its name. A lookup
// that fails finds nothing, as it would for anyone else.
func found(ctx context.Context, server string, r Record) bool {
	answer, err := lookup(ctx, server, r.Name, dns.StringToType[r.Type])
	if err != nil {
		return false
	}
	for _, rr := range answer {
		h := rr.Header()
		if dns.TypeToString[h.Rrtype] != r.Type || normalName(h.Name) != r.Name {
			continue
		}
		value := strings.TrimPrefix(rr.String(), h.String())
		if txt, ok := rr.(*dns.TXT); ok {
			value = strings.Join(txt.Txt, "")
		}
		if normalValue(r.Type, value) == r.Value {
			return true
		}
	}
	return false
}
