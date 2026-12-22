package dnspub

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/libdns/libdns"
	"github.com/miekg/dns"
)

// Addresses is each host's address records at addrs, for hosts that lead to this server.
func Addresses(hosts []string, addrs []netip.Addr) []Record {
	var out []Record
	for _, h := range hosts {
		for _, ip := range addrs {
			if r := Address(h, ip); !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	return out
}

// LookupHosts is the state of each of needed, all address records, as the internet sees it. It asks the
// domain's own name servers: a resolver goes on answering "no such name" for up to an hour after a record is
// set, to someone who looked before setting it.
func LookupHosts(ctx context.Context, needed []Record) ([]Status, error) {
	resolver, err := systemResolver()
	if err != nil {
		return nil, err
	}
	at := map[string][]Record{}
	out := make([]Status, 0, len(needed))
	for _, need := range needed {
		key := need.Name + " " + need.Type
		have, ok := at[key]
		if !ok {
			if have, err = lookupHost(ctx, resolver, need.Name, need.Type); err != nil {
				return nil, err
			}
			at[key] = have
		}
		out = append(out, StateOf(need, have))
	}
	return out, nil
}

// lookupHost is host's records of typ, those a CNAME leads to included.
func lookupHost(ctx context.Context, resolver, host, typ string) ([]Record, error) {
	servers := nameServers(ctx, resolver, host)
	var answer []dns.RR
	err := errors.New("no name server")
	// A zone below the one asked answers with its own name servers instead: three steps are plenty.
	for range 3 {
		var in *dns.Msg
		if in, err = askAny(ctx, servers, host, typ); err != nil {
			break
		}
		if answer = in.Answer; len(answer) > 0 || in.Authoritative {
			break
		}
		next := serverAddresses(ctx, in.Ns)
		if len(next) == 0 {
			break
		}
		servers = next
	}
	if err != nil {
		// Name servers out of reach from here: the resolver's word, late as it may be.
		if answer, err = lookup(ctx, resolver, host, dns.StringToType[typ]); err != nil {
			return nil, err
		}
	}
	var out []Record
	alias := ""
	for _, rr := range answer {
		switch rr := rr.(type) {
		case *dns.A:
			out = append(out, hostRecord(host, rr.A))
		case *dns.AAAA:
			out = append(out, hostRecord(host, rr.AAAA))
		case *dns.CNAME:
			alias = rr.Target
		}
	}
	if len(out) > 0 || alias == "" {
		return out, nil
	}
	// The name an alias leads to may be in another zone.
	network := "ip4"
	if typ == "AAAA" {
		network = "ip6"
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, network, alias)
	if err != nil {
		var none *net.DNSError
		if errors.As(err, &none) && none.IsNotFound {
			return nil, nil
		}
		return nil, err
	}
	for _, ip := range addrs {
		out = append(out, Address(host, ip))
	}
	return out, nil
}

func hostRecord(host string, ip net.IP) Record {
	a, _ := netip.AddrFromSlice(ip)
	return Address(host, a)
}

// nameServers are the name servers of the closest zone above host. The host itself is never asked about: that
// answer is the one a resolver would keep.
func nameServers(ctx context.Context, resolver, host string) []string {
	labels := strings.Split(normalName(host), ".")
	for i := 1; i < len(labels); i++ {
		answer, err := lookup(ctx, resolver, strings.Join(labels[i:], "."), dns.TypeNS)
		if err != nil {
			continue
		}
		if servers := serverAddresses(ctx, answer); len(servers) > 0 {
			return servers
		}
	}
	return nil
}

func serverAddresses(ctx context.Context, records []dns.RR) []string {
	var out []string
	for _, rr := range records {
		ns, ok := rr.(*dns.NS)
		if !ok {
			continue
		}
		// One that doesn't resolve leaves the others to ask.
		addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", ns.Ns)
		if err != nil {
			continue
		}
		for _, ip := range addrs {
			out = append(out, net.JoinHostPort(ip.Unmap().String(), "53"))
		}
		// Two servers' addresses are enough to get an answer.
		if len(out) >= 4 {
			break
		}
	}
	return out
}

// askAny is the first answer of servers.
func askAny(ctx context.Context, servers []string, host, typ string) (*dns.Msg, error) {
	err := errors.New("dnspub: no name server to ask")
	for _, server := range servers {
		q := new(dns.Msg)
		q.SetQuestion(dns.Fqdn(host), dns.StringToType[typ])
		asked, cancel := context.WithTimeout(ctx, lookupTimeout)
		var c dns.Client
		var in *dns.Msg
		in, _, err = c.ExchangeContext(asked, q, server)
		cancel()
		if err != nil {
			continue
		}
		if in.Rcode == dns.RcodeSuccess || in.Rcode == dns.RcodeNameError {
			return in, nil
		}
		err = errors.New("dnspub: " + server + " answered " + dns.RcodeToString[in.Rcode])
	}
	return nil, err
}

// PublishHosts sets each of needed, all address records, through prov: a missing one always, one there with
// another value only with replace. It answers their states after.
func PublishHosts(ctx context.Context, prov Provider, needed []Record, replace bool) ([]Status, error) {
	z := &zoneRecords{prov: prov, read: map[string][]libdns.Record{}}
	states, err := z.states(ctx, needed)
	if err != nil {
		return nil, err
	}
	for _, s := range states {
		if s.State == StateMissing || replace && s.State == StateWrong {
			if err := z.apply(ctx, s, needed); err != nil {
				return nil, err
			}
		}
	}
	z.read = map[string][]libdns.Record{}
	return z.states(ctx, needed)
}
