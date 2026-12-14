package dnspub

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/eigenpost/webmail/backend/internal/mailadmin"
	"github.com/eigenpost/webmail/backend/internal/mailadmin/moxtest"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
)

// The contract's zone file vector: records in any order, one of another zone
// passed by.
var zoneVector = []Record{
	{"mta-sts.example.com", "CNAME", "mail.example.com."},
	{"_smtp._tls.example.com", "TXT", "v=TLSRPTv1; rua=mailto:tls-reports@example.com"},
	{"example.com", "TXT", "v=spf1 mx -all"},
	{"mail.example.com", "A", "192.0.2.10"},
	{"2026a._domainkey.example.com", "TXT", "v=DKIM1;h=sha256;k=ed25519;p=MCowBQ"},
	{"_dmarc.example.com", "TXT", "v=DMARC1;p=reject;rua=mailto:dmarc-reports@example.com"},
	{"autoconfig.example.com", "CNAME", "mail.example.com."},
	{"example.com", "MX", "10 mail.example.com."},
	{"_mta-sts.example.com", "TXT", "v=STSv1; id=20261214"},
}

const zoneVectorFile = `$ORIGIN example.com.
$TTL 3600
@	IN	MX	10 mail.example.com.
@	IN	TXT	"v=spf1 mx -all"
2026a._domainkey	IN	TXT	"v=DKIM1;h=sha256;k=ed25519;p=MCowBQ"
_dmarc	IN	TXT	"v=DMARC1;p=reject;rua=mailto:dmarc-reports@example.com"
_mta-sts	IN	TXT	"v=STSv1; id=20261214"
_smtp._tls	IN	TXT	"v=TLSRPTv1; rua=mailto:tls-reports@example.com"
autoconfig	IN	CNAME	mail.example.com.
mail	IN	A	192.0.2.10
mta-sts	IN	CNAME	mail.example.com.
`

// body is a zone file after its header comments, which must name Eigenpost
// and when it was made.
func body(t *testing.T, file []byte, made time.Time) string {
	t.Helper()
	head, rest, _ := strings.Cut(string(file), "$ORIGIN")
	if !strings.Contains(head, "Eigenpost") || !strings.Contains(head, made.UTC().Format(time.RFC3339)) {
		t.Errorf("header = %q", head)
	}
	for _, l := range strings.Split(strings.TrimSuffix(head, "\n"), "\n") {
		if !strings.HasPrefix(l, ";") {
			t.Errorf("header line %q isn't a comment", l)
		}
	}
	return "$ORIGIN" + rest
}

// parseZone reads a zone file back into records as Eigenpost compares them.
func parseZone(t *testing.T, file []byte) []Record {
	t.Helper()
	zp := dns.NewZoneParser(strings.NewReader(string(file)), "", "")
	var out []Record
	for rr, ok := zp.Next(); ok; rr, ok = zp.Next() {
		if rr.Header().Ttl != 3600 {
			t.Errorf("TTL of %s", rr)
		}
		h := rr.Header()
		value := strings.TrimPrefix(rr.String(), h.String())
		if txt, ok := rr.(*dns.TXT); ok {
			value = strings.Join(txt.Txt, "")
		}
		typ := dns.TypeToString[h.Rrtype]
		out = append(out, Record{normalName(h.Name), typ, normalValue(typ, value)})
	}
	if err := zp.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestZoneFileVector(t *testing.T) {
	t.Parallel()
	made := time.Date(2026, 12, 14, 15, 40, 21, 0, time.UTC)
	file := ZoneFile("example.com", zoneVector, made)
	if got := body(t, file, made); got != zoneVectorFile {
		t.Errorf("zone file =\n%s\nwant\n%s", got, zoneVectorFile)
	}
	got, want := parseZone(t, file), slices.Clone(zoneVector)
	slices.SortFunc(got, compareRecords)
	slices.SortFunc(want, compareRecords)
	if !slices.Equal(got, want) {
		t.Errorf("parsed back =\n%v\nwant\n%v", got, want)
	}
}

// A TXT over 255 bytes is split into strings of at most 255 on one line.
func TestZoneFileLongTXT(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 300)
	file := ZoneFile("example.com", []Record{{"x._domainkey.example.com", "TXT", long}}, time.Now())
	want := "x._domainkey\tIN\tTXT\t\"" + strings.Repeat("a", 255) + "\" \"" + strings.Repeat("a", 45) + "\"\n"
	if !strings.HasSuffix(string(file), "$TTL 3600\n"+want) {
		t.Errorf("zone file =\n%s", file)
	}
	if got := parseZone(t, file); len(got) != 1 || got[0].Value != long {
		t.Errorf("parsed back = %v", got)
	}
}

func compareRecords(a, b Record) int {
	return strings.Compare(a.Name+" "+a.Type+" "+a.Value, b.Name+" "+b.Type+" "+b.Value)
}

// Without a provider each name's zone is the one its SOA names, else its
// domain: here example.com is found, and the mail host in example.net, whose
// SOA nothing answers, gets a zone of its own name.
func TestZoneFilesWithoutProvider(t *testing.T) {
	useResolver(t, newFakeDNS(t, "example.com"))
	fake := moxtest.New(t)
	server, err := mailadmin.NewMox(fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := server.DomainAdd(t.Context(), "example.com", "postmaster@example.com", "postmaster"); err != nil {
		t.Fatal(err)
	}
	p := &Publisher{
		Connect: func(context.Context) (Provider, error) { return nil, nil },
		Server:  server,
		Addresses: func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.1")}
		},
	}
	files, err := p.ZoneFiles(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files["example.com"] == nil || !strings.Contains(string(files["mail.example.net"]), "@\tIN\tA\t192.0.2.1\n") {
		t.Fatalf("files = %q", files)
	}
	recs := parseZone(t, files["example.com"])
	if !slices.Contains(recs, Record{"_dmarc.example.com", "TXT", "v=DMARC1;p=reject"}) || !slices.Contains(recs, Record{"example.com", "MX", "10 mail.example.net."}) {
		t.Errorf("example.com = %v", recs)
	}
}
