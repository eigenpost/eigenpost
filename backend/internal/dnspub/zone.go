package dnspub

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/libdns/libdns"
	"github.com/miekg/dns"
)

// moduleRecords is what every libdns module Eigenpost uses gives.
type moduleRecords interface {
	libdns.RecordGetter
	libdns.RecordAppender
	libdns.RecordDeleter
}

// publishTTL is the TTL of a record published without one, as in the zone
// files: some providers refuse 0 and others would serve it uncached.
const publishTTL = time.Hour

// systemResolver is the host:port of the resolver SOA lookups ask for every
// provider but rfc2136; a test answers from its own.
var systemResolver = func() (string, error) {
	conf, err := dns.ClientConfigFromFile("/etc/resolv.conf")
	if err != nil {
		return "", fmt.Errorf("dnspub: the system resolver: %w", err)
	}
	if len(conf.Servers) == 0 {
		return "", errors.New("dnspub: no resolver in /etc/resolv.conf")
	}
	return net.JoinHostPort(conf.Servers[0], conf.Port), nil
}

// soaProvider is a libdns module whose zones are found by asking DNS for a
// name's SOA, then confirmed with the provider. It keeps each answer for its
// life: one request or one order.
type soaProvider struct {
	rec moduleRecords
	// server answers the SOA lookups, host:port; "" asks the system resolver.
	server string
	mu     sync.Mutex
	zones  map[string]string // name → its zone, "" for none
	// reached are the zones the provider answers for, confirmed once each.
	reached map[string]bool
}

func newSOAProvider(rec moduleRecords, server string) *soaProvider {
	return &soaProvider{rec: rec, server: server, zones: map[string]string{}, reached: map[string]bool{}}
}

// The modules take zones as libdns says, with the final dot; Eigenpost
// passes them without.

func (p *soaProvider) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	return p.rec.GetRecords(ctx, zone+".")
}

func (p *soaProvider) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	out := make([]libdns.Record, 0, len(recs))
	for _, rec := range recs {
		rr := rec.RR()
		if rr.TTL == 0 {
			rr.TTL = publishTTL
		}
		typed, err := rr.Parse()
		if err != nil {
			return nil, err
		}
		out = append(out, typed)
	}
	return p.rec.AppendRecords(ctx, zone+".", out)
}

// DeleteRecords deletes the zone's records equal to recs, as the provider
// answered them: some providers delete only by the ID they gave a record.
func (p *soaProvider) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	list, err := p.GetRecords(ctx, zone)
	if err != nil {
		return nil, err
	}
	var gone []libdns.Record
	for _, have := range list {
		h := fromZone(have, zone)
		if slices.ContainsFunc(recs, func(r libdns.Record) bool { return fromZone(r, zone) == h }) {
			gone = append(gone, have)
		}
	}
	if len(gone) == 0 {
		return nil, nil
	}
	return p.rec.DeleteRecords(ctx, zone+".", gone)
}

// Zone is the zone that holds name by its SOA, "" when the provider doesn't
// answer for that zone. Only failing to reach the provider is an error: a
// zone the provider refuses is one it doesn't reach.
func (p *soaProvider) Zone(ctx context.Context, name string) (string, error) {
	name = normalName(name)
	p.mu.Lock()
	defer p.mu.Unlock()
	if zone, ok := p.zones[name]; ok {
		return zone, nil
	}
	zone, err := soaZone(ctx, p.server, name)
	if err != nil {
		return "", err
	}
	if zone != "" {
		reached, ok := p.reached[zone]
		if !ok {
			_, err := p.GetRecords(ctx, zone)
			if err != nil && unreachable(err) {
				return "", err
			}
			reached = err == nil
			p.reached[zone] = reached
		}
		if !reached {
			zone = ""
		}
	}
	p.zones[name] = zone
	return zone, nil
}

// unreachable reports whether err is a failure to reach a server at all,
// rather than its refusal.
func unreachable(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded)
}

// soaZone is the zone that holds name, "" for none: of name and each parent
// above the top level, the first whose SOA server answers. server is
// host:port; "" asks the system resolver.
func soaZone(ctx context.Context, server, name string) (string, error) {
	if server == "" {
		var err error
		if server, err = systemResolver(); err != nil {
			return "", err
		}
	}
	labels := strings.Split(normalName(name), ".")
	var c dns.Client
	for i := 0; i < len(labels)-1; i++ {
		candidate := dns.Fqdn(strings.Join(labels[i:], "."))
		q := new(dns.Msg)
		q.SetQuestion(candidate, dns.TypeSOA)
		in, _, err := c.ExchangeContext(ctx, q, server)
		if err != nil {
			return "", fmt.Errorf("dnspub: the SOA of %s: %w", candidate, err)
		}
		for _, rr := range in.Answer {
			if soa, ok := rr.(*dns.SOA); ok && strings.EqualFold(soa.Hdr.Name, candidate) {
				return normalName(candidate), nil
			}
		}
	}
	return "", nil
}
