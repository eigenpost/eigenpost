// Package terminal is setup without a browser: the same questions on the terminal, or no questions at all for a
// script or an AI agent, which gives every answer as an option and reads the outcome as JSON. After the
// install it answers the same setup the browser would, so either can take over from the other.
package terminal

import (
	"errors"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/installer/server/answers"
)

// Usage is what `eigenpost setup --help` prints.
const Usage = `Usage: eigenpost setup [options]

Sets Eigenpost up. It asks for what the options leave open, and goes on where an earlier run stopped. On a server
that is set up, it adds the hosts and sites it is given.

What to install:
  --services WHAT       mail: a full mail server with the webmail; webmail: only the webmail, for mail kept elsewhere
  --domain NAME         the mail domain (mail)
  --mail-host NAME      the mail server's host name, where the webmail answers too (mail; default mail.<domain>)
  --webmail-host NAME   the webmail's host name (webmail)
  --admin-host NAME     the admin app's host name (default admin.<domain>); again for more

Who uses it:
  --admin ADDRESS       the first administrator: a new mailbox (mail), or one that exists (webmail)
  --sign-in WHO         domains: people on your domains; anyone: anyone with a mail account
  --imap HOST[:PORT]    the mail server (webmail), when it can't be found by the administrator's domain;
  --smtp HOST[:PORT]    both or neither

DNS records:
  --dns PROVIDER        set them through cloudflare, hetzner, route53, digitalocean, desec or rfc2136
  --replace-records     replace records of the names above that lead elsewhere
  --skip-dns-check      install before the names lead to this server, as when a proxy is in front of it

Without questions:
  --yes                 ask nothing; say what is missing instead
  --json                the same, with the outcome as JSON on standard output

Secrets are never options. They go in the environment, or in a file named by the same variable with _FILE after it:
  EIGENPOST_ADMIN_PASSWORD   the administrator's password. Without it, setup ends with a link to choose one at
  EIGENPOST_DNS_TOKEN        the DNS provider's API token, Route 53's secret access key or rfc2136's TSIG key
Providers' settings: EIGENPOST_DNS_ACCESS_KEY_ID and EIGENPOST_DNS_REGION (route53); EIGENPOST_DNS_SERVER (host:port),
EIGENPOST_DNS_KEY_NAME and EIGENPOST_DNS_KEY_ALGORITHM (rfc2136).

The server:
  --dir FOLDER          where everything is kept (default /opt/eigenpost)
  --ip ADDRESS[,…]      the addresses the mail server listens on (default: this server's outgoing ones)
  --public-ip ADDRESS   the public address, when the server's own is private
  --own-proxy           a web server of yours does HTTPS and passes both hosts on (webmail)
  --forward HOST=URL    pass another web site's requests on to its web server, such as http://127.0.0.1:8888 (mail)
  --redirect HOST=URL   redirect another host's requests (mail). Again for more, both

Exit status: 0 set up, 1 failed, 2 an answer is missing or can't be, 3 waiting for something outside this server,
such as DNS records; run the same command again to go on.
`

// endpointValue is a mail server's address as the setup API takes it.
type endpointValue = settings.Endpoint

// Options are what the command line and the environment answer beforehand.
type Options struct {
	Answers answers.Answers
	Admin   string
	SignIn  string
	// Password is the administrator's; never printed or logged.
	Password       string
	IMAP, SMTP     *endpointValue
	Yes, JSON      bool
	ReplaceRecords bool
	SkipDNSCheck   bool
	// Engine are the options the engine script takes as they are.
	Engine []string
}

// New reports whether o answers anything only a new install asks.
func (o Options) New() bool {
	a := o.Answers
	return a.Kind+a.Domain+a.MailHost+a.WebmailHost+o.Admin+o.SignIn != "" || o.IMAP != nil || o.SMTP != nil
}

// refused is an option that can't be.
type refused struct{ option, message string }

func (r *refused) Error() string { return r.option + ": " + r.message }

// Parse reads args and the environment.
func Parse(args []string) (Options, error) {
	var o Options
	provider := ""
	texts := map[string]*string{
		"--services": &o.Answers.Kind, "--domain": &o.Answers.Domain, "--mail-host": &o.Answers.MailHost,
		"--webmail-host": &o.Answers.WebmailHost, "--public-ip": &o.Answers.PublicIP,
		"--admin": &o.Admin, "--sign-in": &o.SignIn, "--dns": &provider,
	}
	switches := map[string]*bool{
		"--yes": &o.Yes, "-y": &o.Yes, "--json": &o.JSON, "--replace-records": &o.ReplaceRecords, "--skip-dns-check": &o.SkipDNSCheck,
	}
	for len(args) > 0 {
		name, value, joined := strings.Cut(args[0], "=")
		args = args[1:]
		if on, ok := switches[name]; ok && !joined {
			*on = true
			continue
		}
		if name == "--own-proxy" && !joined {
			o.Engine = append(o.Engine, name)
			continue
		}
		text, known := texts[name]
		switch name {
		case "--admin-host", "--ip", "--forward", "--redirect", "--imap", "--smtp":
			known = true
		}
		if !known {
			return o, &refused{name, "no such option; eigenpost setup --help lists them"}
		}
		if !joined {
			if len(args) == 0 {
				return o, &refused{name, "needs a value"}
			}
			value, args = args[0], args[1:]
		}
		if value = strings.TrimSpace(value); value == "" {
			return o, &refused{name, "needs a value"}
		}
		switch {
		case text != nil:
			*text = value
		case name == "--imap" || name == "--smtp":
			e, err := endpoint(name, value)
			if err != nil {
				return o, err
			}
			if name == "--imap" {
				o.IMAP = &e
			} else {
				o.SMTP = &e
			}
		case name == "--admin-host" && o.Answers.AdminHost == "":
			o.Answers.AdminHost = value
		default:
			o.Engine = append(o.Engine, name, value)
		}
	}
	a := &o.Answers
	if a.Kind == "" {
		// The names say it.
		if a.Domain+a.MailHost != "" {
			a.Kind = answers.KindMail
		} else if a.WebmailHost != "" {
			a.Kind = answers.KindWebmail
		}
	}
	if o.SignIn != "" && o.SignIn != signInDomains && o.SignIn != signInAnyone {
		return o, &refused{"--sign-in", "takes domains or anyone"}
	}
	if (o.IMAP == nil) != (o.SMTP == nil) {
		return o, &refused{"--imap", "goes with --smtp"}
	}
	var err error
	if o.Password, err = secret("EIGENPOST_ADMIN_PASSWORD"); err != nil {
		return o, err
	}
	if provider == "" {
		return o, nil
	}
	a.DNS = &answers.DNS{Provider: provider, Fields: map[string]string{}}
	for field, name := range answers.DNSFieldNames {
		if v := os.Getenv("EIGENPOST_DNS_" + name); v != "" {
			a.DNS.Fields[field] = v
		}
	}
	a.DNS.Token, err = secret("EIGENPOST_DNS_TOKEN")
	return o, err
}

// secret is the value of the environment variable name, or of the file name_FILE names.
func secret(name string) (string, error) {
	if v := os.Getenv(name); v != "" {
		return v, nil
	}
	path := os.Getenv(name + "_FILE")
	if path == "" {
		return "", nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", &refused{name + "_FILE", err.Error()}
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// endpoint reads HOST[:PORT]: the usual ports, encrypted as they are everywhere.
func endpoint(option, value string) (settings.Endpoint, error) {
	e := settings.Endpoint{Host: value, Port: 993, TLS: "tls"}
	if option == "--smtp" {
		e.Port = 465
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		n, err := strconv.Atoi(port)
		if err != nil {
			return e, &refused{option, "not a port: " + port}
		}
		e.Host, e.Port = host, n
	}
	if e.Port == 143 || e.Port == 587 {
		e.TLS = "starttls"
	}
	return e, nil
}

// optionOf is the option that gives the answer field, as the checks and the setup API name them.
func optionOf(field string) string {
	switch field {
	case "kind":
		return "--services"
	case "domain", "smtp", "imap", "server":
		return "--" + field
	case "mailHost":
		return "--mail-host"
	case "webmailHost":
		return "--webmail-host"
	case "adminHost":
		return "--admin-host"
	case "publicIP":
		return "--public-ip"
	case "provider":
		return "--dns"
	case "token":
		return "EIGENPOST_DNS_TOKEN"
	case "address":
		return "--admin"
	case "password":
		return "EIGENPOST_ADMIN_PASSWORD"
	case "signIn":
		return "--sign-in"
	}
	if name, ok := answers.DNSFieldNames[strings.TrimPrefix(field, "fields.")]; ok {
		return "EIGENPOST_DNS_" + name
	}
	return field
}

// asRefused is err as an option that can't be, nil when it isn't about an answer.
func asRefused(err error) *refused {
	var field *answers.FieldError
	if errors.As(err, &field) {
		return &refused{optionOf(field.Field), field.Message}
	}
	var r *refused
	if errors.As(err, &r) {
		return r
	}
	var no *refusal
	if errors.As(err, &no) && no.Field != "" {
		return &refused{optionOf(no.Field), no.Message}
	}
	return nil
}
