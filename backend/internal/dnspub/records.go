package dnspub

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/libdns/libdns"
)

// Record is one DNS record: its absolute name in lower case without the final
// dot, its type, and its value as a zone file writes it after the type, a TXT
// as one unquoted string.
type Record struct {
	Name  string
	Type  string
	Value string
}

// A record's state, as the API names it.
const (
	// StatePublished: a record of Eigenpost's kind with the needed value is there.
	StatePublished = "published"
	// StateWrong: one of its kind is there with another value.
	StateWrong = "wrong"
	// StateMissing: none of its kind is there.
	StateMissing = "missing"
	// StateManual: the name is in no zone the token reaches.
	StateManual = "manual"
)

// Status is a needed record and its state in the zone, as the API shows it.
// Found holds the values of Eigenpost's kind seen at the name that differ from
// the needed one; a value of another type is written with its type first.
type Status struct {
	Name  string   `json:"name"`
	Type  string   `json:"type"`
	Value string   `json:"value"`
	State string   `json:"state"`
	Found []string `json:"found"`
}

func (s Status) record() Record { return Record{Name: s.Name, Type: s.Type, Value: s.Value} }

// recordStrings is the quoted strings of a record mox splits over lines for
// zone files.
var recordStrings = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)

// recordSpace is the run of spaces mox pads record names with.
var recordSpace = regexp.MustCompile(`^(\S+)\s+`)

// Lines keeps only the records of mox's zone file lines, one line each, as a
// DNS provider's form takes them: no comments, no zone file directives, and a
// record split over lines in parentheses joined into one string.
func Lines(lines []string) []string {
	out := []string{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") || strings.HasPrefix(line, "$") {
			continue
		}
		if head, rest, ok := strings.Cut(line, "("); ok {
			var joined strings.Builder
			for _, m := range recordStrings.FindAllStringSubmatch(rest, -1) {
				joined.WriteString(m[1])
			}
			line = strings.TrimSpace(head) + ` "` + joined.String() + `"`
		}
		out = append(out, recordSpace.ReplaceAllString(line, "$1 "))
	}
	return out
}

// published are the types Eigenpost publishes; others mox lists stay for the
// administrator. mox lists TLSA only once the zone is signed, commented out
// before.
var published = []string{"MX", "TXT", "CNAME", "SRV", "CAA", "A", "AAAA", "TLSA"}

// ParseLine reads one of Lines' records, false for a type Eigenpost doesn't
// publish or a line it can't read.
func ParseLine(line string) (Record, bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return Record{}, false
	}
	typ := strings.ToUpper(fields[1])
	if !slices.Contains(published, typ) {
		return Record{}, false
	}
	rest := strings.TrimSpace(strings.TrimSpace(line)[len(fields[0]):])
	value := strings.TrimSpace(rest[len(fields[1]):])
	if typ == "TXT" {
		text, err := strconv.Unquote(value)
		if err != nil {
			return Record{}, false
		}
		value = text
	}
	return Record{Name: normalName(fields[0]), Type: typ, Value: normalValue(typ, value)}, true
}

// normalValue is value as records are compared: names in lower case with the
// final dot, single spaces, CAA as libdns writes it.
func normalValue(typ, value string) string {
	switch typ {
	case "MX", "CNAME", "SRV", "NS":
		fields := strings.Fields(strings.ToLower(value))
		if n := len(fields); n > 0 && !strings.HasSuffix(fields[n-1], ".") {
			fields[n-1] += "."
		}
		return strings.Join(fields, " ")
	case "TLSA":
		return strings.Join(strings.Fields(strings.ToLower(value)), " ")
	case "A", "AAAA":
		if ip, err := netip.ParseAddr(value); err == nil {
			return ip.Unmap().String()
		}
	case "CAA":
		if rec, err := (libdns.RR{Name: "@", Type: "CAA", Data: value}).Parse(); err == nil {
			caa := rec.(libdns.CAA)
			caa.Tag = strings.ToLower(caa.Tag)
			return caa.RR().Data
		}
	}
	return value
}

// fromZone is a record a provider answered for zone.
func fromZone(rec libdns.Record, zone string) Record {
	rr := rec.RR()
	name := normalName(libdns.AbsoluteName(rr.Name, zone+"."))
	value := rr.Data
	if rr.Type == "TXT" {
		// shortcut: a TXT of several strings comes back as `a" "b`; joined
		// as one, which is how every record Eigenpost publishes is meant.
		value = strings.ReplaceAll(strings.Trim(value, `"`), `" "`, "")
	}
	return Record{Name: name, Type: rr.Type, Value: normalValue(rr.Type, value)}
}

// toZone is r as a provider takes it in zone.
func toZone(r Record, zone string) (libdns.Record, error) {
	return libdns.RR{Name: libdns.RelativeName(r.Name, zone), Type: r.Type, Data: r.Value}.Parse()
}

// txtKinds start the TXT records Eigenpost owns beside others at the same
// name. A needed TXT of none of them (DKIM) owns every TXT at its name.
var txtKinds = []string{"v=spf1", "v=DMARC1", "v=STSv1", "v=TLSRPTv1"}

func txtKind(value string) string {
	for _, k := range txtKinds {
		if len(value) >= len(k) && strings.EqualFold(value[:len(k)], k) {
			return k
		}
	}
	return ""
}

// owns reports whether have, a record at need's name, is of Eigenpost's kind
// for need: of its type (and TXT of its kind), or anything at all at a name
// it puts a CNAME on. A CAA is only ever added, so owns only its equal.
func owns(need, have Record) bool {
	switch {
	case need.Type == "CNAME":
		return true
	case have.Type != need.Type:
		return false
	case need.Type == "CAA":
		return have.Value == need.Value
	case need.Type == "TXT":
		k := txtKind(need.Value)
		return k == "" || txtKind(have.Value) == k
	}
	return true
}

// StateOf is need's state among at, the zone's records at its name.
func StateOf(need Record, at []Record) Status {
	s := Status{Name: need.Name, Type: need.Type, Value: need.Value, State: StateMissing, Found: []string{}}
	have := false
	for _, r := range at {
		if r.Name != need.Name || !owns(need, r) {
			continue
		}
		switch {
		case r.Type == need.Type && r.Value == need.Value:
			have = true
		case r.Type == need.Type:
			s.Found = append(s.Found, r.Value)
		default:
			s.Found = append(s.Found, r.Type+" "+r.Value)
		}
	}
	switch {
	case len(s.Found) > 0:
		s.State = StateWrong
	case have:
		s.State = StatePublished
	}
	return s
}

// wrongOnes are the zone records at need's name that a fix deletes: those of
// Eigenpost's kind with another value, other than one needed too (a second
// TLSA at the name).
func wrongOnes(need Record, needed []Record, at []libdns.Record, zone string) []libdns.Record {
	var out []libdns.Record
	for _, rec := range at {
		r := fromZone(rec, zone)
		if r.Name == need.Name && owns(need, r) && r != need && !slices.Contains(needed, r) {
			out = append(out, rec)
		}
	}
	return out
}

// Needed is every record a domain needs: mox's lines for it (Lines' output),
// and an A and AAAA at the server's addresses for each of hosts that is the
// domain or below it, mox's own mail host among them. A name mox puts a CNAME
// on gets no address of its own.
func Needed(domain string, lines []string, hosts []string, addrs []netip.Addr) []Record {
	domain = normalName(domain)
	var out []Record
	add := func(r Record) {
		if !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	for _, line := range lines {
		if r, ok := ParseLine(line); ok {
			add(r)
		}
	}
	for _, h := range append(MailHosts(out), hosts...) {
		h = normalName(h)
		cname := slices.ContainsFunc(out, func(r Record) bool { return r.Name == h && r.Type == "CNAME" })
		if !under(h, domain) || cname {
			continue
		}
		for _, ip := range addrs {
			add(Address(h, ip))
		}
	}
	return out
}

// Address is the A or AAAA record of host at ip.
func Address(host string, ip netip.Addr) Record {
	typ := "A"
	if ip.Unmap().Is6() {
		typ = "AAAA"
	}
	return Record{Name: normalName(host), Type: typ, Value: ip.Unmap().String()}
}

// MailHosts are the hosts the MX records among records point at.
func MailHosts(records []Record) []string {
	var out []string
	for _, r := range records {
		if r.Type != "MX" {
			continue
		}
		if f := strings.Fields(r.Value); len(f) == 2 && !slices.Contains(out, normalName(f[1])) {
			out = append(out, normalName(f[1]))
		}
	}
	return out
}
