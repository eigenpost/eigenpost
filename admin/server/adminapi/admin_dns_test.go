package adminapi

import (
	"bytes"
	"context"
	"net"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/eigenpost/eigenpost/admin/server/dnspub"
	"github.com/eigenpost/eigenpost/admin/server/dnspub/cftest"
	"github.com/eigenpost/eigenpost/admin/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
)

const bundledSettings = `
webmail: "https://mail.example.com"
bundled:
  imap: {host: "mox", port: 1143, tls: "none"}
  smtp: {host: "mox", port: 1587, tls: "none"}
  admin: "http://mox:1080/admin/"
  adminPasswordFile: mox-admin
`

// testPublisher publishes through cf for server; connected says whether a
// provider is connected.
func testPublisher(server *mailadmin.Mox, cf *cftest.Server, connected func() bool) *dnspub.Publisher {
	return &dnspub.Publisher{
		Connect: func(context.Context) (dnspub.Provider, error) {
			if !connected() {
				return nil, nil
			}
			return dnspub.New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
		},
		Server: server,
		Addresses: func(context.Context) publicaddr.Addresses {
			return publicaddr.Addresses{IPv4: netip.MustParseAddr("192.0.2.1")}
		},
	}
}

// newDNSMailFixture is the mail admin routes with example.org on the fake
// mox, and a fake Cloudflare holding the zones example.org and example.net.
func newDNSMailFixture(t *testing.T, connected bool) (*mailAdminFixture, *cftest.Server) {
	t.Helper()
	f := newMailAdminFixture(t)
	cf := cftest.New(t, "example.org", "example.net")
	f.h, f.handler = newMailAdminHandlers(MailAdmin{
		Auth: f.auth, Server: f.h.Server, Activity: f.activity, Background: t.Context(),
		DNS: testPublisher(f.h.Server, cf, func() bool { return connected }),
	}, time.Now)
	return f, cf
}

func recordState(t *testing.T, answer map[string]any, name, typ string) map[string]any {
	t.Helper()
	records, _ := answer["records"].([]any)
	for _, r := range records {
		if m := r.(map[string]any); m["name"] == name && m["type"] == typ {
			return m
		}
	}
	t.Fatalf("no %s %s in %v", typ, name, answer)
	return nil
}

// Adding a domain publishes its records; a wrong MX is listed, changed only
// by Fix, which names the record or fixes all.
func TestMailAdminDNS(t *testing.T) {
	t.Parallel()
	f, cf := newDNSMailFixture(t, true)
	cf.Add("example.org", cftest.Record{Type: "MX", Name: "example.org", Content: "old.example.net", Priority: 10})
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	if !slices.Contains(f.activity.lines(), adminID+" dns.publish example.org") {
		t.Errorf("activity = %v", f.activity.lines())
	}

	got := f.expect("GET", "/api/v1/admin/domains/example.org/dns", nil, 200, "")
	if got["zone"] != "example.org" || recordState(t, got, "_dmarc.example.org", "TXT")["state"] != "published" {
		t.Errorf("GET = %v", got)
	}
	mx := recordState(t, got, "example.org", "MX")
	if mx["state"] != "wrong" || !slices.Equal(mx["found"].([]any), []any{"10 old.example.net."}) || mx["value"] != "10 mail.example.net." {
		t.Errorf("MX = %v", mx)
	}
	// The mail host is in another zone, and not the domain's.
	if records := got["records"].([]any); slices.ContainsFunc(records, func(r any) bool { return r.(map[string]any)["name"] == "mail.example.net" }) {
		t.Errorf("records = %v", records)
	}

	f.expect("POST", "/api/v1/admin/domains/example.org/dns", map[string]string{"name": "example.org"}, 400, "invalid_request")
	out := f.expect("POST", "/api/v1/admin/domains/example.org/dns", map[string]string{"name": "www.example.org", "type": "A"}, 400, "invalid_request")
	if out["field"] != "name" {
		t.Errorf("not needed = %v", out)
	}
	fixed := f.expect("POST", "/api/v1/admin/domains/example.org/dns", map[string]string{"name": "example.org", "type": "MX"}, 200, "")
	if recordState(t, fixed, "example.org", "MX")["state"] != "published" {
		t.Errorf("after the fix = %v", fixed)
	}
	f.expect("POST", "/api/v1/admin/domains/example.org/dns", nil, 200, "")
	f.expect("GET", "/api/v1/admin/domains/example.com/dns", nil, 404, "not_found")
}

// soaServer answers the SOA of each of zones, and nothing else, until the
// test ends; it is the address.
func soaServer(t *testing.T, zones ...string) string {
	t.Helper()
	return dnsServer(t, zones, nil)
}

// dnsServer answers the SOA of each of zones and the records of recs, until
// the test ends; it is the address.
func dnsServer(t *testing.T, zones []string, recs []dns.RR) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, r *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(r)
		q := r.Question[0]
		if q.Qtype == dns.TypeSOA && slices.Contains(zones, strings.TrimSuffix(q.Name, ".")) {
			m.Answer = []dns.RR{&dns.SOA{Hdr: dns.RR_Header{Name: q.Name, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 60},
				Ns: "ns.example.net.", Mbox: "hostmaster.example.net.", Serial: 1, Refresh: 60, Retry: 60, Expire: 60, Minttl: 60}}
		}
		for _, rr := range recs {
			if strings.EqualFold(rr.Header().Name, q.Name) && rr.Header().Rrtype == q.Qtype {
				m.Answer = append(m.Answer, rr)
			}
		}
		if err := w.WriteMsg(m); err != nil {
			t.Errorf("DNS server: %v", err)
		}
	})}
	done := make(chan error, 1)
	go func() { done <- srv.ActivateAndServe() }()
	t.Cleanup(func() {
		if err := srv.Shutdown(); err != nil {
			t.Errorf("DNS server shutdown: %v", err)
		}
		if err := <-done; err != nil {
			t.Errorf("DNS server: %v", err)
		}
	})
	return pc.LocalAddr().String()
}

// Without a provider each zone holding the server's records is listed with
// how many: example.org's own five (MX, SPF, DMARC, two DKIM), and
// example.net's five plus the mail host's A and two TLSA, which both domains
// need once.
func TestMailAdminZones(t *testing.T) {
	t.Parallel()
	f, _ := newDNSMailFixture(t, false)
	f.h.DNS.Resolver = soaServer(t, "example.org", "example.net")
	for _, d := range []string{"example.org", "example.net"} {
		f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": d}, 201, "")
	}
	_, _, list := f.do(adminID, "GET", "/api/v1/admin/dns/zones", nil)
	want := []any{map[string]any{"zone": "example.net", "records": 8.0}, map[string]any{"zone": "example.org", "records": 5.0}}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("zones = %v, want %v", list, want)
	}
}

// The summary counts, per zone, the records a plain lookup finds at their
// value: here all but example.org's DMARC record, which says p=none.
func TestMailAdminDNSSummary(t *testing.T) {
	t.Parallel()
	f, _ := newDNSMailFixture(t, false)
	zones := []string{"example.org", "example.net"}
	f.h.DNS.Resolver = soaServer(t, zones...)
	for _, d := range zones {
		f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": d}, 201, "")
	}
	files, err := f.h.DNS.ZoneFiles(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var recs []dns.RR
	for _, file := range files {
		zp := dns.NewZoneParser(bytes.NewReader(file), "", "")
		for rr, ok := zp.Next(); ok; rr, ok = zp.Next() {
			if txt, ok := rr.(*dns.TXT); ok && rr.Header().Name == "_dmarc.example.org." {
				txt.Txt = []string{"v=DMARC1;p=none"}
			}
			recs = append(recs, rr)
		}
		if err := zp.Err(); err != nil {
			t.Fatal(err)
		}
	}
	f.h.DNS.Resolver = dnsServer(t, zones, recs)
	got := f.expect("GET", "/api/v1/admin/dns/summary", nil, 200, "")
	want := map[string]any{
		"provider": "",
		"zones": []any{
			map[string]any{"zone": "example.net", "records": 8.0, "inPlace": 8.0},
			map[string]any{"zone": "example.org", "records": 5.0, "inPlace": 4.0},
		},
		"certificates": map[string]any{"count": 0.0, "nextExpiry": nil},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("summary = %v, want %v", got, want)
	}
}

// A zone's file holds the records whose names are in it, the mail host's in
// its own zone; a zone holding none is 404.
func TestMailAdminZoneFile(t *testing.T) {
	t.Parallel()
	f, _ := newDNSMailFixture(t, true)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	get := func(zone string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/api/v1/admin/dns/zones/"+zone+"/file", nil)
		req = req.WithContext(api.WithUserContext(req.Context(), auth.User{ID: adminID}))
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)
		return rec
	}
	rec := get("example.org")
	body := rec.Body.String()
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/dns" ||
		rec.Header().Get("Content-Disposition") != `attachment; filename="example.org.zone"` ||
		!strings.Contains(body, "$ORIGIN example.org.\n") || !strings.Contains(body, "_dmarc\tIN\tTXT\t\"v=DMARC1;p=reject\"\n") ||
		strings.Contains(body, "mail.example.net\tIN\tA") {
		t.Errorf("example.org = %d %v\n%s", rec.Code, rec.Header(), body)
	}
	if rec := get("example.net"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "mail\tIN\tA\t192.0.2.1\n") {
		t.Errorf("example.net = %d\n%s", rec.Code, rec.Body)
	}
	if rec := get("example.com"); rec.Code != 404 || !strings.Contains(rec.Body.String(), `"not_found"`) {
		t.Errorf("a zone holding none = %d %s", rec.Code, rec.Body)
	}
}

// Without a provider the routes answer 409 and adding a domain publishes
// nothing; without a bundled server, 404.
func TestMailAdminDNSWithoutProvider(t *testing.T) {
	t.Parallel()
	f, cf := newDNSMailFixture(t, false)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	if len(cf.Records("example.org")) != 0 {
		t.Errorf("published without a provider: %v", cf.Records("example.org"))
	}
	f.expect("GET", "/api/v1/admin/domains/example.org/dns", nil, 409, "no_dns_provider")
	f.expect("POST", "/api/v1/admin/domains/example.org/dns", nil, 409, "no_dns_provider")
	// The records to copy are as before.
	if records := f.expect("GET", "/api/v1/admin/domains/example.org/records", nil, 200, "")["records"].([]any); len(records) == 0 {
		t.Error("no records to copy")
	}

	none := newMailAdminFixture(t)
	none.h, none.handler = newMailAdminHandlers(MailAdmin{Auth: none.auth, Background: t.Context()}, time.Now)
	none.expect("GET", "/api/v1/admin/domains/example.org/dns", nil, 404, "not_found")
	none.expect("POST", "/api/v1/admin/domains/example.org/dns", nil, 404, "not_found")
}

// Removing a signing key that is no longer needed deletes its TXT record, by
// hand and when its week is over.
func TestMailAdminDNSRemovedDKIM(t *testing.T) {
	t.Parallel()
	f, cf := newDNSMailFixture(t, true)
	f.expect("POST", "/api/v1/admin/domains", map[string]string{"domain": "example.org"}, 201, "")
	year := strconv.Itoa(time.Now().Year())
	spare := year + "b._domainkey.example.org"
	if len(cf.At(spare, "TXT")) != 1 {
		t.Fatalf("the spare's record wasn't published: %v", cf.Records("example.org"))
	}
	f.expect("DELETE", "/api/v1/admin/domains/example.org/dkim/"+year+"b", nil, 204, "")
	if len(cf.At(spare, "TXT")) != 0 || len(cf.At(year+"a._domainkey.example.org", "TXT")) != 1 {
		t.Errorf("records = %v", cf.Records("example.org"))
	}

	// The daily pass removes a retired key and its record.
	cf.Add("example.org", cftest.Record{Type: "TXT", Name: spare, Content: `"v=DKIM1;p=old"`})
	if err := f.h.Server.DKIMAdd(t.Context(), "example.org", year+"b"); err != nil {
		t.Fatal(err)
	}
	store := &memoryDKIMKeys{}
	ref := mailadmin.DKIMKeyRef{Domain: "example.org", Selector: year + "b"}
	if err := store.SaveDKIMKeyDates(t.Context(), ref, mailadmin.DKIMKeyDates{RemoveAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	retire := DKIMRetirement{Server: f.h.Server, Store: store, DNS: f.h.DNS}
	if n, err := retire.RemoveDueKeys(t.Context(), time.Now()); err != nil || n != 1 {
		t.Fatalf("RemoveDueKeys = %d, %v", n, err)
	}
	if len(cf.At(spare, "TXT")) != 0 {
		t.Errorf("the retired key's record is still there: %v", cf.At(spare, "TXT"))
	}
}

// newDNSSettingsFixture is the settings routes beside a bundled server with
// example.com, and a fake Cloudflare.
func newDNSSettingsFixture(t *testing.T, zones ...string) (*settingsFixture, *cftest.Server) {
	t.Helper()
	f := &settingsFixture{t: t, activity: &memActivity{}, fake: moxtest.New(t)}
	f.cfg, f.store, f.rows = newSettingsStore(t, bundledSettings)
	mox, err := mailadmin.NewMox(f.fake.URL, moxtest.Password)
	if err != nil {
		t.Fatal(err)
	}
	if err := mox.DomainAdd(t.Context(), "example.com", "postmaster@example.com", "postmaster"); err != nil {
		t.Fatal(err)
	}
	f.fake.SetWebserver(`{"WebDNSDomainRedirects":[],"WebDomainRedirects":null,"WebHandlers":[{"LogName":"eigenpost","Domain":"mail.example.com","PathRegexp":"^/","WebForward":{"StripPath":false,"URL":"http://127.0.0.1:8090/","ResponseHeaders":null}}]}`)
	cf := cftest.New(t, zones...)
	cf.Token = "cf-token"
	f.handler = NewSettingsAdminHandlers(SettingsAdmin{
		Auth: &mailAdminAuth{}, Settings: f.store, Activity: f.activity, AdminHosts: mox.SetAdminHosts,
		DNSCheck: func(ctx context.Context, dns config.DNS, token string) (dnspub.Reach, error) {
			return dnspub.CheckToken(ctx, dns, token, cf.Client(), []string{"example.com", "example.org"})
		},
		DNSWrite: func(ctx context.Context, dns config.DNS, token, zone string) error {
			return dnspub.CheckWrite(ctx, dns, token, cf.Client(), zone)
		},
		DNS: testPublisher(mox, cf, func() bool { return f.cfg.DNS().Provider != "" }),
	})
	return f, cf
}

// Saving the token checks it first; it is sealed, never answered, and the
// records go out at once.
func TestSettingsAdminDNS(t *testing.T) {
	t.Parallel()
	f, cf := newDNSSettingsFixture(t, "example.com", "example.net")
	all := f.expect("GET", "/api/v1/admin/settings", "", 200, "")
	if v := all["dns"].(map[string]any)["value"].(map[string]any); v["provider"] != "" || v["tokenSet"] != false {
		t.Errorf("dns before = %v", v)
	}
	out := f.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"cloudflare","token":"wrong"}`, 422, "dns_token_failed")
	if out["problem"] != "token" {
		t.Errorf("refused = %v", out)
	}
	f.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"cloudflare"}`, 400, "invalid_request")
	f.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"other","token":"cf-token"}`, 400, "invalid_request")
	if len(cf.Records("example.com")) != 0 {
		t.Fatal("published before a token was saved")
	}

	out = f.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"cloudflare","token":"cf-token"}`, 200, "")
	v := out["value"].(map[string]any)
	if v["provider"] != "cloudflare" || v["tokenSet"] != true || !slices.Equal(v["zones"].([]any), []any{"example.com"}) ||
		!slices.Equal(v["warnings"].([]any), []any{"more_zones"}) || v["token"] != nil {
		t.Errorf("saved = %v", v)
	}
	if len(cf.At("_dmarc.example.com", "TXT")) != 1 || len(cf.At("mail.example.com", "A")) != 1 {
		t.Errorf("records = %v", cf.Records("example.com"))
	}
	// A new admin host gets its address.
	f.expect("PUT", "/api/v1/admin/settings/adminHosts", `{"hosts":["admin.example.com"]}`, 200, "")
	if a := cf.At("admin.example.com", "A"); len(a) != 1 || a[0].Content != "192.0.2.1" {
		t.Errorf("admin host A = %v", a)
	}
	// The kept token is checked again when none is sent.
	f.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"cloudflare","tokenSet":true}`, 200, "")
	// Another provider's fields are checked first, and it doesn't take the kept token.
	for body, field := range map[string]string{
		`{"provider":"route53","fields":{}}`:                                            "fields.accessKeyId",
		`{"provider":"route53","fields":{"accessKeyId":"AKIAEXAMPLE00000","zone":"x"}}`: "fields.zone",
		`{"provider":"route53","fields":{"accessKeyId":"AKIAEXAMPLE00000"}}`:            "token",
	} {
		if out := f.expect("PUT", "/api/v1/admin/settings/dns", body, 400, "invalid_request"); out["field"] != field {
			t.Errorf("%s: field %v, want %s", body, out["field"], field)
		}
	}
	f.expect("DELETE", "/api/v1/admin/settings/dns", "", 200, "")
	if f.cfg.DNS().Provider != "" || len(cf.At("_dmarc.example.com", "TXT")) != 1 {
		t.Error("disconnecting didn't disconnect, or removed records")
	}
	lines := f.activity.lines()
	if !slices.Contains(lines, adminID+" dns.publish example.com") || !slices.Contains(lines, adminID+" settings.dns ") {
		t.Errorf("activity = %v", lines)
	}

	none := newSettingsFixture(t)
	none.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"cloudflare","token":"cf-token"}`, 404, "not_found")
	if _, ok := none.expect("GET", "/api/v1/admin/settings", "", 200, "")["dns"]; ok {
		t.Error("dns listed without a bundled server")
	}
}

// Checking a provider answers what it reaches, and whether it may add and
// delete a record, saving nothing; it fails as saving would.
func TestSettingsAdminDNSCheck(t *testing.T) {
	t.Parallel()
	f, cf := newDNSSettingsFixture(t, "example.com")
	out := f.expect("POST", "/api/v1/admin/dns/check", `{"provider":"cloudflare","fields":{},"token":"cf-token"}`, 200, "")
	want := map[string]any{
		"zones": []any{map[string]any{"zone": "example.com", "domains": []any{"example.com"}}}, "missing": []any{"example.org"},
		"canWrite": true, "warnings": []any{},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("check = %v, want %v", out, want)
	}
	if left := cf.At("_eigenpost-check.example.com", "TXT"); len(left) != 0 {
		t.Errorf("the test record stayed: %v", left)
	}
	if f.cfg.DNS().Provider != "" || len(cf.Records("example.com")) != 0 {
		t.Error("checking saved or published")
	}

	cf.RefuseChanges("_eigenpost-check.example.com")
	out = f.expect("POST", "/api/v1/admin/dns/check", `{"provider":"cloudflare","fields":{},"token":"cf-token"}`, 200, "")
	if out["canWrite"] != false || out["writeProblem"] == nil || strings.Contains(out["writeProblem"].(string), "cf-token") {
		t.Errorf("refused write = %v", out)
	}

	if out := f.expect("POST", "/api/v1/admin/dns/check", `{"provider":"cloudflare","fields":{}}`, 400, "invalid_request"); out["field"] != "token" {
		t.Errorf("no token = %v", out)
	}
	f.expect("POST", "/api/v1/admin/dns/check", `{"provider":"cloudflare","fields":{},"token":"wrong"}`, 422, "dns_token_failed")
	f.expect("POST", "/api/v1/admin/dns/check", `{"provider":"route53","fields":{}}`, 400, "invalid_request")
}

// A token reaching none of the server's domains isn't saved.
func TestSettingsAdminDNSNoZone(t *testing.T) {
	t.Parallel()
	f, _ := newDNSSettingsFixture(t, "example.net")
	out := f.expect("PUT", "/api/v1/admin/settings/dns", `{"provider":"cloudflare","token":"cf-token"}`, 422, "dns_token_failed")
	if out["problem"] != "no_zone" || f.cfg.DNS().Provider != "" {
		t.Errorf("no zone = %v", out)
	}
}
