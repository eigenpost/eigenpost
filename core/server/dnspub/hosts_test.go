package dnspub

import (
	"net/http"
	"net/netip"
	"testing"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/dnspub/cftest"
)

var thisServer = []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}

func wantStates(t *testing.T, got []Status, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d records, want %d: %+v", len(got), len(want), got)
	}
	for i, s := range got {
		if s.State != want[i] {
			t.Errorf("%s %s is %s, want %s", s.Name, s.Type, s.State, want[i])
		}
	}
}

func TestLookupHosts(t *testing.T) {
	f := newFakeDNS(t, "example.com")
	useResolver(t, f)
	needed := Addresses([]string{"mail.example.com", "admin.example.com"}, thisServer)
	got, err := LookupHosts(t.Context(), needed)
	if err != nil {
		t.Fatal(err)
	}
	wantStates(t, got, StateMissing, StateMissing, StateMissing, StateMissing)

	f.add("example.com", "mail.example.com. 60 IN A 192.0.2.10")
	f.add("example.com", "admin.example.com. 60 IN A 198.51.100.7")
	if got, err = LookupHosts(t.Context(), needed); err != nil {
		t.Fatal(err)
	}
	wantStates(t, got, StatePublished, StateMissing, StateWrong, StateMissing)
	if got[2].Found[0] != "198.51.100.7" {
		t.Errorf("found %v", got[2].Found)
	}
}

func TestPublishHosts_ReplacesOnlyWhenTold(t *testing.T) {
	cf := cftest.New(t, "example.com")
	cf.Add("example.com", cftest.Record{Type: "A", Name: "admin.example.com", Content: "198.51.100.7"})
	needed := Addresses([]string{"mail.example.com", "admin.example.com"}, thisServer[:1])
	publish := func(replace bool) []Status {
		t.Helper()
		prov, err := New(config.DNS{Provider: config.DNSCloudflare}, "token", &http.Client{Transport: cf.Client().Transport})
		if err != nil {
			t.Fatal(err)
		}
		states, err := PublishHosts(t.Context(), prov, needed, replace)
		if err != nil {
			t.Fatal(err)
		}
		return states
	}
	wantStates(t, publish(false), StatePublished, StateWrong)
	if at := cf.At("admin.example.com", "A"); len(at) != 1 || at[0].Content != "198.51.100.7" {
		t.Errorf("changed without being told: %v", at)
	}
	wantStates(t, publish(true), StatePublished, StatePublished)
	if at := cf.At("admin.example.com", "A"); len(at) != 1 || at[0].Content != "192.0.2.10" {
		t.Errorf("not replaced: %v", at)
	}
}

func TestReverse(t *testing.T) {
	f := newFakeDNS(t, "2.0.192.in-addr.arpa")
	useResolver(t, f)
	ip := thisServer[0]
	if names, err := Reverse(t.Context(), ip); err != nil || len(names) != 0 {
		t.Fatalf("without a record: %v, %v", names, err)
	}
	f.add("2.0.192.in-addr.arpa", "10.2.0.192.in-addr.arpa. 60 IN PTR mail.example.com.")
	if names, err := Reverse(t.Context(), ip); err != nil || len(names) != 1 || names[0] != "mail.example.com" {
		t.Errorf("names %v, %v", names, err)
	}
}
