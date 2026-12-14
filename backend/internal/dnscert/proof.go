package dnscert

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"

	"github.com/libdns/libdns"

	"github.com/eigenpost/webmail/backend/internal/dnspub"
)

// proof is one DNS-01 proof: a TXT record of value at name in zone.
type proof struct {
	prov        dnspub.Provider
	zone        string
	name, value string
}

func (p proof) record() libdns.TXT {
	return libdns.TXT{Name: libdns.RelativeName(p.name, p.zone), Text: p.value}
}

// present adds the proof's TXT beside any other at the name.
func (p proof) present(ctx context.Context) error {
	if _, err := p.prov.AppendRecords(ctx, p.zone, []libdns.Record{p.record()}); err != nil {
		return fmt.Errorf("dnscert: add the DNS proof at %s: %w", p.name, err)
	}
	return nil
}

// cleanup deletes exactly the proof's TXT.
func (p proof) cleanup(ctx context.Context) error {
	_, err := p.prov.DeleteRecords(ctx, p.zone, []libdns.Record{p.record()})
	return err
}

// authoritative reports whether every name server of zone answers value
// among the TXT records at name, asking them directly so no cache answers.
func authoritative(ctx context.Context, zone, name, value string) (bool, error) {
	servers, err := net.DefaultResolver.LookupNS(ctx, zone)
	if err != nil {
		return false, err
	}
	if len(servers) == 0 {
		return false, errors.New("dnscert: the zone has no name servers")
	}
	for _, ns := range servers {
		server := net.JoinHostPort(strings.TrimSuffix(ns.Host, "."), "53")
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server)
		}}
		txt, err := r.LookupTXT(ctx, name)
		if err != nil || !slices.Contains(txt, value) {
			return false, err
		}
	}
	return true, nil
}
