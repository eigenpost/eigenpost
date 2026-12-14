package config

import (
	"maps"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// KeyDNS is the DNS provider setting, which Eigenpost publishes its own DNS
// records and proves certificates through.
const KeyDNS = "dns"

// The DNS providers, as the API and the operator file name them.
const (
	DNSCloudflare   = "cloudflare"
	DNSHetzner      = "hetzner"
	DNSRoute53      = "route53"
	DNSDigitalOcean = "digitalocean"
	DNSDeSEC        = "desec"
	DNSRFC2136      = "rfc2136"
)

// DNS is a DNS provider and its plain settings. Its one secret (an API token,
// Route 53's secret access key, a TSIG key) is kept apart, never here.
type DNS struct {
	// Provider is "" for none.
	Provider string
	// Fields are the provider's settings, defaults filled in.
	Fields map[string]string
}

// dnsFields are each provider's fields and their defaults, "" for a field
// that must be given.
var dnsFields = map[string]map[string]string{
	DNSCloudflare:   {},
	DNSHetzner:      {},
	DNSRoute53:      {"accessKeyId": "", "region": "us-east-1"},
	DNSDigitalOcean: {},
	DNSDeSEC:        {},
	DNSRFC2136:      {"server": "", "keyName": "", "keyAlgorithm": "hmac-sha256"},
}

// tsigAlgorithms are the key algorithms rfc2136 takes.
var tsigAlgorithms = []string{"hmac-sha256", "hmac-sha512", "hmac-sha384", "hmac-sha224", "hmac-sha1"}

var (
	awsRegion = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]+$`)
	awsKeyID  = regexp.MustCompile(`^[A-Z0-9]{16,128}$`)
	dnsName   = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*\.?$`)
)

// dnsFieldError is what is wrong with a provider or one of its fields:
// "provider" or "fields.<name>".
type dnsFieldError struct{ field, reason string }

// NewDNS checks a DNS provider the admin app sets and its fields, filling in
// defaults. A field left out, unknown or malformed is a *SettingError naming
// "fields.<name>".
func NewDNS(provider string, fields map[string]string) (DNS, error) {
	d, ferr := checkDNS(provider, fields)
	if ferr != nil {
		return DNS{}, &SettingError{Key: KeyDNS, Field: ferr.field, Reason: ferr.reason}
	}
	return d, nil
}

func checkDNS(provider string, fields map[string]string) (DNS, *dnsFieldError) {
	known, ok := dnsFields[provider]
	if !ok {
		return DNS{}, &dnsFieldError{"provider", "must be one of " + strings.Join(slices.Sorted(maps.Keys(dnsFields)), ", ")}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if _, ok := known[name]; !ok {
			return DNS{}, &dnsFieldError{"fields." + name, provider + " has no such field"}
		}
	}
	out := DNS{Provider: provider, Fields: map[string]string{}}
	for _, name := range slices.Sorted(maps.Keys(known)) {
		v := strings.TrimSpace(fields[name])
		if v == "" {
			v = known[name]
		}
		if v == "" {
			return DNS{}, &dnsFieldError{"fields." + name, "required"}
		}
		if reason := badDNSField(name, v); reason != "" {
			return DNS{}, &dnsFieldError{"fields." + name, reason}
		}
		out.Fields[name] = v
	}
	return out, nil
}

// badDNSField is what is wrong with a field's value, "" for nothing.
func badDNSField(name, v string) string {
	switch name {
	case "region":
		if !awsRegion.MatchString(v) {
			return "not an AWS region, such as us-east-1"
		}
	case "accessKeyId":
		if !awsKeyID.MatchString(v) {
			return "not an AWS access key ID"
		}
	case "server":
		host, port, err := net.SplitHostPort(v)
		if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
			return "must be host:port, such as ns1.example.com:53"
		}
	case "keyName":
		if !dnsName.MatchString(v) {
			return "not a key name, such as eigenpost-key"
		}
	case "keyAlgorithm":
		if !slices.Contains(tsigAlgorithms, v) {
			return "must be one of " + strings.Join(tsigAlgorithms, ", ")
		}
	}
	return ""
}

// rawDNS is the operator file's dns block: provider, and the provider's
// fields beside it.
type rawDNS map[string]yString

// buildDNS reads the DNS provider, none without one. It needs the bundled
// server: only it has records for Eigenpost to publish. The secret is in the
// environment, never the file.
func buildDNS(r rawDNS, bundled bool) (DNS, error) {
	if r == nil {
		return DNS{}, nil
	}
	if !bundled {
		return DNS{}, fieldErr("dns", 0, "needs bundled: only the bundled mail server's records are published")
	}
	fields := map[string]string{}
	for name, v := range r {
		if name != "provider" {
			fields[name] = v.val
		}
	}
	d, ferr := checkDNS(strings.TrimSpace(r["provider"].val), fields)
	if ferr == nil {
		return d, nil
	}
	key := strings.TrimPrefix(ferr.field, "fields.")
	line := r[key].line
	if line == 0 {
		line = r["provider"].line
	}
	return DNS{}, fieldErr("dns."+key, line, "%s", ferr.reason)
}

// DNS is the DNS provider in force, Provider "" for none.
func (c *Config) DNS() DNS {
	if c == nil {
		return DNS{}
	}
	if o := c.overrides(); o.DNS != nil {
		return *o.DNS
	}
	return c.dns
}

// FileDNS is the operator file's DNS provider, Provider "" for none.
func (c *Config) FileDNS() DNS { return c.dns }
