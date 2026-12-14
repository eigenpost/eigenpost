package dnspub

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/eigenpost/webmail/backend/internal/config"
	"github.com/eigenpost/webmail/backend/internal/dnspub/cftest"
)

func TestCheckToken(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		zones         []string
		token         string
		readsSettings bool
		down          bool
		problem       string
		warnings      []string
	}{
		{name: "dns only, our zone", zones: []string{"example.com"}, warnings: []string{}},
		{name: "a subdomain's zone", zones: []string{"mail.example.com"}, warnings: []string{}},
		{name: "more zones", zones: []string{"example.com", "example.net"}, warnings: []string{WarnMoreZones}},
		{name: "more zones than a page", zones: []string{"example.com", "a.example.net", "b.example.net", "c.example.net", "d.example.net", "e.example.net", "f.example.net"}, warnings: []string{WarnMoreZones}},
		{name: "more than dns", zones: []string{"example.com"}, readsSettings: true, warnings: []string{WarnMoreThanDNS}},
		{name: "refused", zones: []string{"example.com"}, token: "other", problem: ProblemToken},
		{name: "no zone", zones: []string{"example.net"}, problem: ProblemNoZone},
		{name: "down", zones: []string{"example.com"}, down: true, problem: ProblemUnreachable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cf := cftest.New(t, tc.zones...)
			cf.Token, cf.ReadsSettings = "cf-token", tc.readsSettings
			cf.SetDown(tc.down)
			token := "cf-token"
			if tc.token != "" {
				token = tc.token
			}
			reach, err := CheckToken(t.Context(), config.DNS{Provider: config.DNSCloudflare}, token, cf.Client(), []string{"mail.example.com", "example.org"})
			var te *TokenError
			switch {
			case tc.problem != "":
				if !errors.As(err, &te) || te.Problem != tc.problem {
					t.Errorf("err = %v, want problem %s", err, tc.problem)
				}
			case err != nil:
				t.Errorf("err = %v", err)
			case !slices.Equal(reach.Warnings, tc.warnings) || len(reach.Zones) != 1 ||
				!slices.Equal(reach.Zones[0].Domains, []string{"mail.example.com"}) || !slices.Equal(reach.Missing, []string{"example.org"}):
				t.Errorf("reach %+v; want warnings %v", reach, tc.warnings)
			}
		})
	}
}

func TestZone(t *testing.T) {
	t.Parallel()
	cf := cftest.New(t, "example.com", "mail.example.com", "example.org")
	p, err := New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"example.com": "example.com", "x.mail.example.com.": "mail.example.com", "Example.ORG": "example.org",
		"notexample.com": "", "example.net": "", "com": "",
	} {
		if got, err := p.Zone(t.Context(), name); err != nil || got != want {
			t.Errorf("Zone(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestZoneOnALaterPage(t *testing.T) {
	t.Parallel()
	zones := make([]string, zonesPerPage+10)
	for i := range zones {
		zones[i] = fmt.Sprintf("z%03d.example", i)
	}
	cf := cftest.New(t, zones...)
	p, err := New(config.DNS{Provider: config.DNSCloudflare}, "cf-token", cf.Client())
	if err != nil {
		t.Fatal(err)
	}
	last := zones[len(zones)-1]
	if got, err := p.Zone(t.Context(), "_dmarc."+last); err != nil || got != last {
		t.Errorf("Zone = %q, %v; want %q", got, err, last)
	}
}
