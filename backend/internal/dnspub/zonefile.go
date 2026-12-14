package dnspub

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// ZoneFile is a BIND zone file (RFC 1035) of records, all in zone, as the API
// gives it: comments naming Eigenpost and made, $ORIGIN and $TTL, then one
// line per record with names relative to the zone, the zone's own first, then
// by name in byte order, type and value. No SOA or NS: it is imported into a
// zone, or $INCLUDEd in one.
func ZoneFile(zone string, records []Record, made time.Time) []byte {
	zone = normalName(zone)
	type line struct{ name, typ, value string }
	lines := make([]line, 0, len(records))
	for _, r := range records {
		name := strings.TrimSuffix(strings.TrimSuffix(r.Name, zone), ".")
		if name == "" {
			name = "@"
		}
		value := r.Value
		if r.Type == "TXT" {
			value = txtStrings(value)
		}
		lines = append(lines, line{name, r.Type, value})
	}
	slices.SortFunc(lines, func(a, b line) int {
		return cmp.Or(
			// "@" sorts first by its own rule, not by its byte.
			cmp.Compare(boolInt(a.name != "@"), boolInt(b.name != "@")),
			strings.Compare(a.name, b.name), strings.Compare(a.typ, b.typ), strings.Compare(a.value, b.value))
	})
	var b strings.Builder
	fmt.Fprintf(&b, "; DNS records Eigenpost needs in %s\n; made %s\n", zone, made.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "$ORIGIN %s.\n$TTL 3600\n", zone)
	for _, l := range lines {
		fmt.Fprintf(&b, "%s\tIN\t%s\t%s\n", l.name, l.typ, l.value)
	}
	return []byte(b.String())
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// txtStrings is a TXT value as quoted strings of at most 255 bytes each,
// separated by a space.
func txtStrings(text string) string {
	var parts []string
	for len(text) > 255 {
		parts = append(parts, quoteTXT(text[:255]))
		text = text[255:]
	}
	return strings.Join(append(parts, quoteTXT(text)), " ")
}

// quoteTXT is one TXT string in quotes, a quote or backslash in it escaped.
func quoteTXT(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// ZoneFiles is the zone file of each zone that holds a record the server
// needs, by zone, as byZone groups them.
func (p *Publisher) ZoneFiles(ctx context.Context, made time.Time) (map[string][]byte, error) {
	byZone, err := p.byZone(ctx)
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(byZone))
	for z, recs := range byZone {
		files[z] = ZoneFile(z, recs, made)
	}
	return files, nil
}

// ZoneCount is a zone and how many of the records the server needs are in
// it.
type ZoneCount struct {
	Zone    string `json:"zone"`
	Records int    `json:"records"`
}

// Zones is each zone that holds a record the server needs, sorted, as
// byZone groups them: the same zones ZoneFiles has files for.
func (p *Publisher) Zones(ctx context.Context) ([]ZoneCount, error) {
	byZone, err := p.byZone(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ZoneCount, 0, len(byZone))
	for _, z := range slices.Sorted(maps.Keys(byZone)) {
		out = append(out, ZoneCount{Zone: z, Records: len(byZone[z])})
	}
	return out, nil
}

// byZone is every record the server needs by the zone it is in: across
// domains, the mail host, admin hosts and sites. A name's zone is the
// provider's when one is connected and reaches it, else the one its SOA
// names (asking p.Resolver), else its domain.
func (p *Publisher) byZone(ctx context.Context) (map[string][]Record, error) {
	prov, err := p.connect(ctx)
	if err != nil && !errors.Is(err, ErrNoProvider) {
		return nil, err
	}
	domains, err := p.Server.Domains(ctx)
	if err != nil {
		return nil, err
	}
	hosts, err := p.webHosts(ctx)
	if err != nil {
		return nil, err
	}
	// Each record, and the name its zone falls back to.
	type owned struct {
		rec    Record
		domain string
	}
	var all []owned
	names := make([]string, 0, len(domains))
	for _, d := range domains {
		name := normalName(d.Name)
		names = append(names, name)
		needed, err := p.needed(ctx, name, hosts)
		if err != nil {
			return nil, err
		}
		for _, r := range needed {
			all = append(all, owned{r, name})
		}
	}
	for _, r := range p.looseAddresses(ctx, names, hosts) {
		all = append(all, owned{r, r.Name})
	}
	zoneOf := map[string]string{}
	byZone := map[string][]Record{}
	for _, o := range all {
		z, ok := zoneOf[o.rec.Name]
		if !ok {
			if z, err = zoneOfName(ctx, prov, p.Resolver, o.rec.Name); err != nil {
				return nil, err
			}
			z = cmp.Or(z, o.domain)
			zoneOf[o.rec.Name] = z
		}
		if !slices.Contains(byZone[z], o.rec) {
			byZone[z] = append(byZone[z], o.rec)
		}
	}
	return byZone, nil
}

// zoneOfName is name's zone from prov when it reaches one, else by its SOA
// at resolver (host:port, "" for the system's); "" for neither.
func zoneOfName(ctx context.Context, prov Provider, resolver, name string) (string, error) {
	if prov != nil {
		zone, err := prov.Zone(ctx, name)
		if err != nil || zone != "" {
			return zone, err
		}
	}
	return soaZone(ctx, resolver, name)
}
