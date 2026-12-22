package answers

import (
	"errors"
	"slices"
	"testing"
)

func mail() Answers {
	return Answers{Kind: KindMail, Domain: "Example.com", MailHost: "mail.example.com.", AdminHost: "admin.example.com"}
}

func TestCheck(t *testing.T) {
	good := mail()
	if err := good.Check(); err != nil || good.Domain != "example.com" || good.MailHost != "mail.example.com" {
		t.Fatalf("%+v, %v", good, err)
	}
	for want, change := range map[string]func(*Answers){
		"kind":        func(a *Answers) { a.Kind = "both" },
		"domain":      func(a *Answers) { a.Domain = "--rollback" },
		"mailHost":    func(a *Answers) { a.MailHost = "mail.example.com; reboot" },
		"webmailHost": func(a *Answers) { a.WebmailHost = "webmail.example.com" },
		"adminHost":   func(a *Answers) { a.AdminHost = "MAIL.example.com" },
		"publicIP":    func(a *Answers) { a.PublicIP = "10.0.0.1" },
		"provider":    func(a *Answers) { a.DNS = &DNS{Provider: "other", Token: "x"} },
		"token":       func(a *Answers) { a.DNS = &DNS{Provider: "desec", Token: "a\nB=c"} },
		"fields.keyName": func(a *Answers) {
			a.DNS = &DNS{Provider: "rfc2136", Token: "x", Fields: map[string]string{"server": "ns.example.com:53"}}
		},
		"fields.server": func(a *Answers) {
			a.DNS = &DNS{Provider: "rfc2136", Token: "x", Fields: map[string]string{"server": "a\"b:53", "keyName": "k"}}
		},
		"fields.anything": func(a *Answers) {
			a.DNS = &DNS{Provider: "desec", Token: "x", Fields: map[string]string{"anything": "y"}}
		},
	} {
		a := mail()
		change(&a)
		var refused *FieldError
		if err := a.Check(); !errors.As(err, &refused) || refused.Field != want {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestEngine_KeepsTheSecretOutOfTheOptions(t *testing.T) {
	a := mail()
	a.DNS = &DNS{Provider: "route53", Token: "s3cret", Fields: map[string]string{"accessKeyId": "AKIAIOSFODNN7EXAMPLE"}}
	if err := a.Check(); err != nil {
		t.Fatal(err)
	}
	options, env := a.Engine()
	if want := []string{"--yes", "--admin-host", "admin.example.com", "--domain", "example.com", "--mail-host", "mail.example.com", "--dns", "route53"}; !slices.Equal(options, want) {
		t.Errorf("options %q", options)
	}
	if want := []string{"EIGENPOST_DNS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE", "EIGENPOST_DNS_REGION=us-east-1", "EIGENPOST_DNS_TOKEN=s3cret"}; !slices.Equal(env, want) {
		t.Errorf("env %q", env)
	}
	w := Answers{Kind: KindWebmail, WebmailHost: "webmail.example.com", AdminHost: "admin.example.com", DNS: a.DNS}
	if err := w.Check(); err != nil {
		t.Fatal(err)
	}
	if options, env := w.Engine(); slices.Contains(options, "--dns") || env != nil {
		t.Errorf("without a mail server: %q %q", options, env)
	}
}
