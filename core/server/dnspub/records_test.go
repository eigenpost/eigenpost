package dnspub

import (
	"net/netip"
	"reflect"
	"slices"
	"testing"
)

func txtAt(name, v string) Record { return Record{Name: name, Type: "TXT", Value: v} }
func mxAt(v string) Record        { return Record{Name: "example.com", Type: "MX", Value: v} }

// ownershipVectors are the contract's: the zone's records at a name, the
// record needed there, and its state.
var ownershipVectors = []struct {
	name  string
	at    []Record
	need  Record
	state string
	found []string
}{
	{"spf beside another TXT", []Record{txtAt("example.com", "v=spf1 mx -all"), txtAt("example.com", "google-site-verification=x")},
		txtAt("example.com", "v=spf1 mx -all"), StatePublished, []string{}},
	{"spf missing beside another TXT", []Record{txtAt("example.com", "google-site-verification=x")},
		txtAt("example.com", "v=spf1 mx -all"), StateMissing, []string{}},
	{"old MX", []Record{mxAt("10 old.example.net.")}, mxAt("10 mail.example.com."), StateWrong, []string{"10 old.example.net."}},
	{"a second MX", []Record{mxAt("10 mail.example.com."), mxAt("20 backup.example.net.")}, mxAt("10 mail.example.com."),
		StateWrong, []string{"20 backup.example.net."}},
	{"an A at a CNAME name", []Record{{Name: "autoconfig.example.com", Type: "A", Value: "192.0.2.1"}},
		Record{Name: "autoconfig.example.com", Type: "CNAME", Value: "mail.example.com."}, StateWrong, []string{"A 192.0.2.1"}},
	{"another spf", []Record{txtAt("example.com", "v=spf1 -all"), txtAt("example.com", "v=DMARC1;p=none")},
		txtAt("example.com", "v=spf1 mx -all"), StateWrong, []string{"v=spf1 -all"}},
	{"a DKIM selector holds only ours", []Record{txtAt("a._domainkey.example.com", "v=DKIM1;p=old")},
		txtAt("a._domainkey.example.com", "v=DKIM1;p=new"), StateWrong, []string{"v=DKIM1;p=old"}},
	{"CAA only added", []Record{{Name: "example.com", Type: "CAA", Value: `0 issue "ca.example.net"`}},
		Record{Name: "example.com", Type: "CAA", Value: `0 issue "letsencrypt.org"`}, StateMissing, []string{}},
	{"old TLSA", []Record{{Name: "_25._tcp.mail.example.com", Type: "TLSA", Value: "3 1 1 0a0b"}},
		Record{Name: "_25._tcp.mail.example.com", Type: "TLSA", Value: "3 1 1 0c0d"}, StateWrong, []string{"3 1 1 0a0b"}},
	{"records elsewhere", []Record{mxAt("10 old.example.net."), {Name: "www.example.com", Type: "A", Value: "192.0.2.9"}},
		Record{Name: "www.example.com", Type: "AAAA", Value: "2001:db8::1"}, StateMissing, []string{}},
}

func TestStateOfVectors(t *testing.T) {
	t.Parallel()
	for _, tc := range ownershipVectors {
		got := StateOf(tc.need, tc.at)
		if got.State != tc.state || !slices.Equal(got.Found, tc.found) {
			t.Errorf("%s: %s %v, want %s %v", tc.name, got.State, got.Found, tc.state, tc.found)
		}
	}
}

// mox's lines become records, comments (and TLSA commented out) left out, and each host under
// the domain gets its addresses.
func TestNeeded(t *testing.T) {
	t.Parallel()
	lines := Lines([]string{
		"; a comment",
		"$TTL 300",
		"example.com.                    MX 10 Mail.example.com.",
		`example.com.                    TXT "v=spf1 ip4:192.0.2.1 mx ~all"`,
		"a._domainkey.example.com.   TXT (\n\t\t\"v=DKIM1;p=AAA\"\n\t\t\"BBB\"\n\t)",
		`_imaps._tcp.example.com.        SRV 0 1 993 mail.example.com.`,
		`_pop3._tcp.example.com.         SRV 0 0 0 .`,
		`autoconfig.example.com.         CNAME mail.example.com.`,
		`_25._tcp.mail.example.com.      TLSA 3 1 1 ABCD`,
		`;; _25._tcp.mail.example.com.   TLSA 3 1 1 ef01`,
		`example.com.                    CAA 0 issue "letsencrypt.org"`,
	})
	addrs := []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1")}
	got := Needed("example.com", lines, []string{"admin.example.com", "site.example.net", "autoconfig.example.com"}, addrs)
	want := []Record{
		{"example.com", "MX", "10 mail.example.com."},
		{"example.com", "TXT", "v=spf1 ip4:192.0.2.1 mx ~all"},
		{"a._domainkey.example.com", "TXT", "v=DKIM1;p=AAABBB"},
		{"_imaps._tcp.example.com", "SRV", "0 1 993 mail.example.com."},
		{"_pop3._tcp.example.com", "SRV", "0 0 0 ."},
		{"autoconfig.example.com", "CNAME", "mail.example.com."},
		{"_25._tcp.mail.example.com", "TLSA", "3 1 1 abcd"},
		{"example.com", "CAA", `0 issue "letsencrypt.org"`},
		{"mail.example.com", "A", "192.0.2.1"},
		{"mail.example.com", "AAAA", "2001:db8::1"},
		{"admin.example.com", "A", "192.0.2.1"},
		{"admin.example.com", "AAAA", "2001:db8::1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Needed =\n%v\nwant\n%v", got, want)
	}
}
