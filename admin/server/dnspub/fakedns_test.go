package dnspub

import (
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
)

// fakeDNS is an authoritative DNS server for its zones, on UDP and TCP at
// one address: it answers SOA queries to anyone, and zone transfers and
// dynamic updates (RFC 2136) signed with its TSIG key.
type fakeDNS struct {
	t    *testing.T
	addr string
	mu   sync.Mutex
	recs map[string][]dns.RR // zone, with the final dot → its records but the SOA
}

const (
	tsigName   = "eigenpost."
	tsigSecret = "c2VjcmV0LXRzaWcta2V5LWZvci10ZXN0cy1vbmx5" // base64, for these tests only
)

func newFakeDNS(t *testing.T, zones ...string) *fakeDNS {
	t.Helper()
	f := &fakeDNS{t: t, recs: map[string][]dns.RR{}}
	for _, z := range zones {
		f.recs[dns.Fqdn(z)] = nil
	}
	secret := map[string]string{tsigName: tsigSecret}
	// One port for both; another program may hold the TCP side, so a few tries.
	var pc net.PacketConn
	var l net.Listener
	for try := 0; l == nil; try++ {
		var err error
		if pc, err = net.ListenPacket("udp", "127.0.0.1:0"); err != nil {
			t.Fatal(err)
		}
		if l, err = net.Listen("tcp", pc.LocalAddr().String()); err != nil {
			if cerr := pc.Close(); cerr != nil {
				t.Fatal(cerr)
			}
			if try == 9 {
				t.Fatal(err)
			}
		}
	}
	f.addr = pc.LocalAddr().String()
	// Updates too, which a server refuses by default.
	accept := func(dns.Header) dns.MsgAcceptAction { return dns.MsgAccept }
	for _, s := range []*dns.Server{
		{PacketConn: pc, Handler: f, TsigSecret: secret, MsgAcceptFunc: accept},
		{Listener: l, Handler: f, TsigSecret: secret, MsgAcceptFunc: accept},
	} {
		done := make(chan error, 1)
		started := make(chan struct{})
		s.NotifyStartedFunc = func() { close(started) }
		go func() { done <- s.ActivateAndServe() }()
		select {
		case <-started:
		case err := <-done:
			t.Fatalf("fake DNS: %v", err)
		}
		t.Cleanup(func() {
			if err := s.Shutdown(); err != nil {
				t.Errorf("fake DNS shutdown: %v", err)
			}
			if err := <-done; err != nil {
				t.Errorf("fake DNS: %v", err)
			}
		})
	}
	return f
}

func (f *fakeDNS) soa(zone string) *dns.SOA {
	return &dns.SOA{Hdr: dns.RR_Header{Name: zone, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 3600},
		Ns: "ns1." + zone, Mbox: "hostmaster." + zone, Serial: 1, Refresh: 3600, Retry: 600, Expire: 86400, Minttl: 300}
}

// add puts the record rr, a zone file line, into zone.
func (f *fakeDNS) add(zone, rr string) {
	r, err := dns.NewRR(rr)
	if err != nil {
		f.t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recs[dns.Fqdn(zone)] = append(f.recs[dns.Fqdn(zone)], r)
}

// at is the zone's records of typ at name, as zone file lines.
func (f *fakeDNS) at(name, typ string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, list := range f.recs {
		for _, rr := range list {
			if strings.EqualFold(rr.Header().Name, dns.Fqdn(name)) && dns.TypeToString[rr.Header().Rrtype] == typ {
				out = append(out, rr.String())
			}
		}
	}
	return out
}

// same reports whether a and b are the same record, whatever their class
// and TTL.
func same(a, b dns.RR) bool {
	key := func(rr dns.RR) string {
		c := dns.Copy(rr)
		c.Header().Class, c.Header().Ttl = dns.ClassINET, 0
		return strings.ToLower(c.String())
	}
	return key(a) == key(b)
}

func (f *fakeDNS) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	m := new(dns.Msg)
	m.SetReply(r)
	m.Authoritative = true
	signed := r.IsTsig() != nil && w.TsigStatus() == nil
	if signed {
		m.SetTsig(tsigName, dns.HmacSHA256, 300, time.Now().Unix())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	q := r.Question[0]
	zone := strings.ToLower(q.Name)
	recs, ok := f.recs[zone]
	switch {
	case r.Opcode == dns.OpcodeUpdate:
		switch {
		case !ok:
			m.Rcode = dns.RcodeNotAuth
		case !signed:
			m.Rcode = dns.RcodeRefused
		default:
			f.recs[zone] = update(recs, r.Ns)
		}
	case q.Qtype == dns.TypeAXFR && ok && signed:
		ch := make(chan *dns.Envelope, 1)
		ch <- &dns.Envelope{RR: append(append([]dns.RR{f.soa(zone)}, recs...), f.soa(zone))}
		close(ch)
		tr := &dns.Transfer{TsigSecret: map[string]string{tsigName: tsigSecret}}
		if err := tr.Out(w, r, ch); err != nil {
			f.t.Errorf("fake DNS transfer: %v", err)
		}
		return
	case q.Qtype == dns.TypeAXFR:
		m.Rcode = dns.RcodeRefused
	case q.Qtype == dns.TypeSOA && ok:
		m.Answer = []dns.RR{f.soa(zone)}
	default:
		// An ordinary lookup: the records at the name, of its type or a CNAME.
		for _, list := range f.recs {
			for _, rr := range list {
				h := rr.Header()
				if strings.EqualFold(h.Name, q.Name) && (h.Rrtype == q.Qtype || h.Rrtype == dns.TypeCNAME) {
					m.Answer = append(m.Answer, rr)
				}
			}
		}
	}
	if err := w.WriteMsg(m); err != nil {
		f.t.Errorf("fake DNS answer: %v", err)
	}
}

// update is recs after an RFC 2136 update section: class ANY deletes a
// name's records (of a type, or all), NONE deletes one, others add one.
func update(recs []dns.RR, changes []dns.RR) []dns.RR {
	for _, c := range changes {
		h := c.Header()
		switch h.Class {
		case dns.ClassANY:
			recs = slices.DeleteFunc(recs, func(rr dns.RR) bool {
				return strings.EqualFold(rr.Header().Name, h.Name) && (h.Rrtype == dns.TypeANY || rr.Header().Rrtype == h.Rrtype)
			})
		case dns.ClassNONE:
			recs = slices.DeleteFunc(recs, func(rr dns.RR) bool { return same(rr, c) })
		default:
			if !slices.ContainsFunc(recs, func(rr dns.RR) bool { return same(rr, c) }) {
				recs = append(recs, c)
			}
		}
	}
	return recs
}

// useResolver makes f the system resolver SOA lookups ask, until the test
// ends. Not for parallel tests: it is the package's.
func useResolver(t *testing.T, f *fakeDNS) {
	old := systemResolver
	systemResolver = func() (string, error) { return f.addr, nil }
	t.Cleanup(func() { systemResolver = old })
}
