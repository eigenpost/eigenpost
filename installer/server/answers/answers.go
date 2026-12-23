// Package answers is what a new install is told in the browser: what runs, under which names, and the DNS
// provider that sets their records. The page checks them to say what is wrong; the root service checks them
// again, as it takes nothing on trust.
package answers

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/publicaddr"
)

// What to run.
const (
	KindMail    = "mail"
	KindWebmail = "webmail"
)

// DNS is a DNS provider and its one secret.
type DNS struct {
	Provider string            `json:"provider"`
	Fields   map[string]string `json:"fields"`
	Token    string            `json:"token"`
}

// Answers are an install's.
type Answers struct {
	Kind string `json:"kind"`
	// Domain and MailHost are a mail server's, WebmailHost the webmail's without one: with one it answers at
	// the mail host.
	Domain      string `json:"domain,omitempty"`
	MailHost    string `json:"mailHost,omitempty"`
	WebmailHost string `json:"webmailHost,omitempty"`
	AdminHost   string `json:"adminHost"`
	// PublicIP is the address the internet reaches a server at whose own is private.
	PublicIP string `json:"publicIP,omitempty"`
	// DNS is nil when the records are set by hand.
	DNS *DNS `json:"dns,omitempty"`
}

// FieldError is an answer that can't be, by its JSON name.
type FieldError struct{ Field, Message string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

var (
	name  = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$`)
	token = regexp.MustCompile(`^[A-Za-z0-9._+/=-]{1,1000}$`)
	// The engine writes the fields into the operator file, and takes these characters only.
	field = regexp.MustCompile(`^[\]\[A-Za-z0-9._:-]{1,255}$`)
)

// Check puts the names in lower case and says what is wrong with the first answer that can't be: a
// *FieldError.
func (a *Answers) Check() error {
	names := []struct {
		field string
		value *string
		used  bool
	}{
		{"domain", &a.Domain, a.Kind == KindMail},
		{"mailHost", &a.MailHost, a.Kind == KindMail},
		{"webmailHost", &a.WebmailHost, a.Kind == KindWebmail},
		{"adminHost", &a.AdminHost, true},
	}
	if a.Kind != KindMail && a.Kind != KindWebmail {
		return &FieldError{"kind", "kind must be mail or webmail"}
	}
	for _, n := range names {
		if !n.used {
			if *n.value != "" {
				return &FieldError{n.field, "not used with " + a.Kind}
			}
			continue
		}
		plain, ok := Name(*n.value)
		*n.value = plain
		if !ok {
			return &FieldError{n.field, "Not a valid name."}
		}
	}
	if a.AdminHost == a.WebHost() {
		return &FieldError{"adminHost", "The admin app needs a name of its own."}
	}
	if a.PublicIP != "" {
		ip, err := netip.ParseAddr(strings.TrimSpace(a.PublicIP))
		if err != nil || !publicaddr.Public(ip) {
			return &FieldError{"publicIP", "Not a public address."}
		}
		a.PublicIP = ip.String()
	}
	if a.DNS != nil {
		return a.DNS.check()
	}
	return nil
}

// Name is typed in the form names are kept in, and whether it can be one.
func Name(typed string) (plain string, ok bool) {
	plain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(typed)), ".")
	return plain, len(plain) <= 253 && name.MatchString(plain)
}

func (d *DNS) check() error {
	conf, err := config.NewDNS(d.Provider, d.Fields)
	if err != nil {
		var refused *config.SettingError
		if errors.As(err, &refused) {
			return &FieldError{refused.Field, refused.Reason}
		}
		return err
	}
	for key, value := range conf.Fields {
		if !field.MatchString(value) {
			return &FieldError{"fields." + key, "holds characters it can't have"}
		}
	}
	d.Fields = conf.Fields
	d.Token = strings.TrimSpace(d.Token)
	if !token.MatchString(d.Token) {
		return &FieldError{"token", "Not a token or key."}
	}
	return nil
}

// WebHost is the name people open the webmail at.
func (a Answers) WebHost() string {
	if a.Kind == KindMail {
		return a.MailHost
	}
	return a.WebmailHost
}

// Hosts are the names that must lead to this server.
func (a Answers) Hosts() []string {
	// An install whose admin app was taken off has none.
	if a.AdminHost == "" {
		return []string{a.WebHost()}
	}
	return []string{a.WebHost(), a.AdminHost}
}

// Engine is the engine script's options for a, and the DNS provider's settings as environment variables: a
// secret is never in a process's arguments. Call it after Check.
func (a Answers) Engine() (options, env []string) {
	options = []string{"--yes", "--admin-host", a.AdminHost}
	if a.PublicIP != "" {
		options = append(options, "--public-ip", a.PublicIP)
	}
	if a.Kind == KindWebmail {
		// Its two names are all the records there are, so nothing is left for a provider to do later.
		return append(options, "--webmail-only", "--webmail-host", a.WebmailHost), nil
	}
	options = append(options, "--domain", a.Domain, "--mail-host", a.MailHost)
	if a.DNS == nil {
		return options, nil
	}
	return append(options, "--dns", a.DNS.Provider), a.DNS.Environment()
}

// Environment is the engine's environment variables for d.
func (d DNS) Environment() []string {
	env := []string{"EIGENPOST_DNS_TOKEN=" + d.Token}
	for key, value := range d.Fields {
		env = append(env, fmt.Sprintf("EIGENPOST_DNS_%s=%s", DNSFieldNames[key], value))
	}
	slices.Sort(env)
	return env
}

// DNSFieldNames are the names of the providers' fields in the environment, after EIGENPOST_DNS_.
var DNSFieldNames = map[string]string{
	"accessKeyId": "ACCESS_KEY_ID", "region": "REGION",
	"server": "SERVER", "keyName": "KEY_NAME", "keyAlgorithm": "KEY_ALGORITHM",
}
