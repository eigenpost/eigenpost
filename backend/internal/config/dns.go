package config

import "strings"

// KeyDNS is the DNS provider setting, which Eigenpost publishes its own DNS
// records and proves certificates through.
const KeyDNS = "dns"

// DNSCloudflare is the one DNS provider so far.
const DNSCloudflare = "cloudflare"

type rawDNS struct {
	Provider yString `yaml:"provider"`
}

// buildDNS reads the DNS provider, "" without one. It needs the bundled
// server: only it has records for Eigenpost to publish. The token is in the
// environment, never the file.
func buildDNS(r *rawDNS, bundled bool) (string, error) {
	if r == nil {
		return "", nil
	}
	if !bundled {
		return "", fieldErr("dns", 0, "needs bundled: only the bundled mail server's records are published")
	}
	p := strings.TrimSpace(r.Provider.val)
	if p != DNSCloudflare {
		return "", fieldErr("dns.provider", r.Provider.line, "must be %s", DNSCloudflare)
	}
	return p, nil
}

// NewDNSProvider checks a DNS provider the admin app sets.
func NewDNSProvider(provider string) (string, error) {
	if provider != DNSCloudflare {
		return "", &SettingError{Key: KeyDNS, Field: "provider", Reason: "must be " + DNSCloudflare}
	}
	return provider, nil
}

// DNSProvider is the DNS provider in force, "" for none.
func (c *Config) DNSProvider() string {
	if c == nil {
		return ""
	}
	if o := c.overrides(); o.DNS != nil {
		return *o.DNS
	}
	return c.dnsProvider
}

// FileDNSProvider is the operator file's DNS provider, "" for none.
func (c *Config) FileDNSProvider() string { return c.dnsProvider }
