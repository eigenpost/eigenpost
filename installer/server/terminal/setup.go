package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/dnspub"
	"github.com/eigenpost/eigenpost/core/server/publicaddr"
	"github.com/eigenpost/eigenpost/installer/server/answers"
	"github.com/eigenpost/eigenpost/installer/server/host"
	"github.com/eigenpost/eigenpost/installer/server/setup"
)

// recordsWait is how long records just set at a provider get to appear.
const recordsWait = 2 * time.Minute

// run is one `eigenpost setup`.
type run struct {
	h *host.Host
	o Options
	// ask is nil when nobody answers questions.
	ask *console
	// say is where progress goes.
	say io.Writer
	// api is where the running setup answers.
	api    string
	report Report
}

// waiting ends a run that something outside this server must happen for first.
type waiting struct{ message string }

func (w *waiting) Error() string { return w.message }

// lacking ends a run whose options leave something open.
type lacking struct{ problems []problem }

func (l *lacking) Error() string { return "Some answers are missing." }

// Setup runs `eigenpost setup` with args and answers the exit status.
func Setup(ctx context.Context, h *host.Host, args []string) int {
	o, err := Parse(args)
	r := &run{h: h, o: o, say: os.Stdout, api: "http://127.0.0.1:8091"}
	// Even what is wrong with the options is JSON to who asked for it.
	if slices.Contains(args, "--json") {
		r.o.JSON, r.say = true, os.Stderr
	}
	if !r.o.JSON && !o.Yes {
		r.ask = newConsole()
	}
	if err == nil {
		err = r.setup(ctx)
	}
	r.end(err)
	if r.o.JSON {
		err = r.report.writeJSON(os.Stdout)
	} else {
		r.report.write(os.Stdout)
	}
	if err != nil && r.o.JSON {
		fmt.Fprintln(os.Stderr, "eigenpost:", err)
		return 1
	}
	return exits[r.report.State]
}

// end puts how the run ended into the report.
func (r *run) end(err error) {
	var w *waiting
	var l *lacking
	switch {
	case err == nil:
		r.report.State = stateDone
	case errors.Is(err, host.ErrBusy):
		r.report.State, r.report.Message = stateWaiting, "Another setup, upgrade or rollback is running. Run this again once it is done; eigenpost status shows it."
	case errors.As(err, &w):
		r.report.State, r.report.Message = stateWaiting, w.message
	case errors.As(err, &l):
		r.report.State, r.report.Message, r.report.Problems = stateInvalid, l.Error(), l.problems
	default:
		if no := asRefused(err); no != nil {
			r.report.State, r.report.Message = stateInvalid, "An answer can't be used."
			r.report.Problems = []problem{{no.option, no.message}}
			return
		}
		r.report.State, r.report.Message = stateFailed, err.Error()
	}
}

func (r *run) setup(ctx context.Context) error {
	// Nothing else is at work, and what the machine stopped under is known to have failed.
	release, err := r.h.Lock()
	if err != nil {
		return err
	}
	err = r.h.CloseInterrupted()
	release()
	if err != nil {
		return err
	}
	installed, err := r.h.Installed()
	if err != nil {
		return err
	}
	if installed {
		if err := r.h.SameVersion(); err != nil {
			return err
		}
		if err := r.keep(); err != nil {
			return err
		}
		link, err := r.h.SetupLink()
		if err != nil {
			return err
		}
		failed, err := r.failed()
		if err != nil {
			return err
		}
		if link == "" && !failed {
			return r.again(ctx)
		}
		if failed {
			installed = false
		}
	}
	if err := r.together(); err != nil {
		return err
	}
	if !installed {
		if err := r.install(ctx); err != nil {
			return err
		}
	}
	if err := r.people(ctx); err != nil {
		var w *waiting
		if errors.As(err, &w) {
			// What is left at the DNS provider needn't wait for it.
			r.outside(ctx)
		}
		return err
	}
	r.report.Message = "Eigenpost is set up."
	r.outside(ctx)
	return nil
}

// together refuses a password without the rest it needs, before anything is installed.
func (r *run) together() error {
	if r.ask != nil || r.o.Password == "" {
		return nil
	}
	var l lacking
	if r.o.Admin == "" {
		l.problems = append(l.problems, problem{"--admin", "the first administrator's address"})
	}
	if r.o.SignIn == "" {
		l.problems = append(l.problems, problem{"--sign-in", "who can sign in: domains or anyone"})
	}
	if len(l.problems) > 0 {
		return &l
	}
	return nil
}

func (r *run) failed() (bool, error) {
	op, err := r.h.LastOperation()
	return op != nil && op.Kind == "install" && op.State == host.Failed, err
}

// keep takes the names of the install that is there. Others given are refused.
func (r *run) keep() error {
	kept, err := r.h.Answers()
	if err != nil {
		return err
	}
	given := r.o.Answers
	for _, n := range []struct{ field, given, kept string }{
		{"kind", given.Kind, kept.Kind}, {"domain", given.Domain, kept.Domain},
		{"mailHost", given.MailHost, kept.MailHost}, {"webmailHost", given.WebmailHost, kept.WebmailHost},
	} {
		if n.given != "" && !strings.EqualFold(n.given, n.kept) {
			return &refused{optionOf(n.field), fmt.Sprintf("Eigenpost is in %s already, with %s", r.h.Dir, nameOr(n.kept))}
		}
	}
	return nil
}

func nameOr(kept string) string {
	if kept == "" {
		return "none"
	}
	return kept
}

// again is setup on an install that is set up: it adds what it is given. The command that set it up, run once
// more, changes nothing.
func (r *run) again(ctx context.Context) error {
	a := r.o.Answers
	adds := len(r.o.Engine) > 0 || a.AdminHost != "" || a.PublicIP != "" || a.DNS != nil
	r.report.Message = "Eigenpost is set up."
	if !r.o.New() {
		options, env := r.o.Engine, []string(nil)
		if a.AdminHost != "" {
			options = append([]string{"--admin-host", a.AdminHost}, options...)
		}
		if a.PublicIP != "" {
			options = append(options, "--public-ip", a.PublicIP)
		}
		if a.DNS != nil {
			options, env = append(options, "--dns", a.DNS.Provider), a.DNS.Environment()
		}
		release, err := r.h.Lock()
		if err != nil {
			return err
		}
		defer release()
		if err := r.h.Change(r.say, env, options...); err != nil {
			return err
		}
		if err := r.h.KeepDir(); err != nil {
			return err
		}
	} else if adds {
		r.report.Message = "Eigenpost is set up already, and nothing was changed. To add a host or a site to it, give only that option."
	}
	r.outside(ctx)
	return nil
}

// install asks what is open, waits for the names and installs.
func (r *run) install(ctx context.Context) error {
	installed, err := r.h.Installed()
	if err != nil {
		return err
	}
	taken := false
	if installed {
		// A try that failed: its names are kept, and its own services may have the ports.
		kept, err := r.h.Answers()
		if err != nil {
			return err
		}
		if admin := r.o.Answers.AdminHost; admin != "" && !strings.EqualFold(admin, kept.AdminHost) {
			return &refused{"--admin-host", fmt.Sprintf("the install that failed has %s; more are added once it is set up", kept.AdminHost)}
		}
		kept.DNS = r.o.Answers.DNS
		r.o.Answers = kept
	} else if taken, err = r.h.OtherWebServer(); err != nil {
		return err
	}
	own, err := host.OwnAddresses()
	if err != nil {
		return err
	}
	if err := r.names(own, taken); err != nil {
		return err
	}
	if err := r.addresses(ctx, own); err != nil {
		return err
	}

	release, err := r.h.Lock()
	if err != nil {
		return err
	}
	defer release()
	// The browser may have been quicker.
	if err := r.h.Installable(r.o.Answers); err != nil {
		return err
	}
	r.report.Step = "install"
	path := filepath.Join(r.h.State, "setup.log")
	log, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	fmt.Fprintln(r.say, "\nInstalling. This takes a few minutes.")
	if err := r.h.Install(r.o.Answers, io.MultiWriter(log, &steps{out: r.say}), r.o.Engine...); err != nil {
		return fmt.Errorf("the install failed: %w. Everything it said is in %s. To try again, run the same command", err, path)
	}
	r.report.Step = ""
	if taken || slices.Contains(r.o.Engine, "--own-proxy") {
		r.report.Forwards = []forward{
			{r.o.Answers.WebHost(), "http://127.0.0.1:8090"}, {r.o.Answers.AdminHost, "http://127.0.0.1:8091"},
		}
	}
	return nil
}

// names fills in what runs and under which names.
func (r *run) names(own []netip.Addr, taken bool) error {
	r.report.Step = "names"
	a := &r.o.Answers
	busy := ""
	if taken {
		busy = "another web server uses port 80 or 443 here"
	}
	askedIP := false
	for {
		if r.ask == nil {
			if l := r.openNames(); len(l) > 0 {
				return &lacking{l}
			}
		} else if err := r.askNames(busy, !askedIP && !publicaddr.Public(own[0])); err != nil {
			return err
		}
		askedIP = true
		err := a.Check()
		if err == nil && a.Kind == answers.KindMail && taken {
			err = &refused{"--services", busy + "; stop it, or install only the webmail"}
		}
		if err == nil && r.o.Admin != "" {
			err = r.adminFits()
		}
		if err == nil {
			return nil
		}
		no := asRefused(err)
		if r.ask == nil || no == nil {
			return err
		}
		blank := map[string]*string{
			"--services": &a.Kind, "--domain": &a.Domain, "--mail-host": &a.MailHost, "--webmail-host": &a.WebmailHost,
			"--admin-host": &a.AdminHost, "--public-ip": &a.PublicIP, "--admin": &r.o.Admin,
		}[no.option]
		if blank == nil {
			return err // a provider's setting from the environment
		}
		fmt.Fprintln(r.say, no.message)
		*blank = ""
		if no.option == "--public-ip" {
			askedIP = false
		}
	}
}

// adminFits refuses an administrator's address the setup after the install would.
func (r *run) adminFits() error {
	if !isAddress(r.o.Admin) {
		return &refused{"--admin", "not an address: " + r.o.Admin}
	}
	domain := r.o.Answers.Domain
	if r.o.Answers.Kind == answers.KindMail && !strings.HasSuffix(strings.ToLower(r.o.Admin), "@"+domain) {
		return &refused{"--admin", "the first administrator's address must be at " + domain}
	}
	return nil
}

// openNames fills in the usual names and answers what only the operator knows.
func (r *run) openNames() []problem {
	a := &r.o.Answers
	switch a.Kind {
	case "":
		return []problem{{"--services", "what to install: mail or webmail"}}
	case answers.KindMail:
		if a.Domain == "" {
			return []problem{{"--domain", "the mail domain, such as example.com"}}
		}
	case answers.KindWebmail:
		if a.WebmailHost == "" {
			return []problem{{"--webmail-host", "the webmail's host name, such as webmail.example.com"}}
		}
	}
	r.usualNames()
	return nil
}

func (r *run) usualNames() {
	a := &r.o.Answers
	if a.Kind == answers.KindMail && a.MailHost == "" {
		a.MailHost = "mail." + a.Domain
	}
	if a.AdminHost == "" {
		a.AdminHost = r.usualAdminHost()
	}
}

func (r *run) usualAdminHost() string {
	domain := r.o.Answers.Domain
	if r.o.Answers.Kind == answers.KindWebmail {
		_, domain, _ = strings.Cut(r.o.Answers.WebmailHost, ".")
	}
	return "admin." + domain
}

func (r *run) askNames(busy string, askIP bool) (err error) {
	a := &r.o.Answers
	if a.Kind == "" {
		r.ask.title("Services")
		a.Kind, err = r.ask.choose("What should this server run?", []choice{
			{answers.KindMail, "Full mail server: mailboxes on your own domain, and the webmail", busy},
			{answers.KindWebmail, "Webmail only: for mail kept elsewhere, such as Gmail", ""},
		})
		if err != nil {
			return err
		}
		r.ask.title("Names")
	}
	if a.Kind == answers.KindMail {
		if a.Domain == "" {
			if a.Domain, err = r.ask.name("Mail domain", ""); err != nil {
				return err
			}
		}
		if a.MailHost == "" {
			if a.MailHost, err = r.ask.name("Mail server host name", "mail."+a.Domain); err != nil {
				return err
			}
		}
	} else if a.WebmailHost == "" {
		if a.WebmailHost, err = r.ask.name("Webmail host name", ""); err != nil {
			return err
		}
	}
	if a.AdminHost == "" {
		if a.AdminHost, err = r.ask.name("Admin app host name", r.usualAdminHost()); err != nil {
			return err
		}
	}
	if askIP && a.PublicIP == "" {
		a.PublicIP, err = r.ask.optional("Public address (empty on a private network)")
	}
	return err
}

// addresses goes on once the names lead to this server.
func (r *run) addresses(ctx context.Context, own []netip.Addr) error {
	r.report.Step = "addresses"
	a := &r.o.Answers
	needed := a.Needed(own)
	states, ready, err := r.look(ctx, needed)
	if err != nil {
		return err
	}
	if r.ask != nil && !ready {
		r.ask.title("Addresses")
	}
	if a.DNS != nil && !ready {
		if states, ready, err = r.publish(ctx, needed, r.o.ReplaceRecords); err != nil {
			return err
		}
	}
	if ready || r.o.SkipDNSCheck {
		return nil
	}
	if r.ask == nil {
		r.report.Records = unset(states)
		message := "Set these DNS records, then run the same command again."
		if a.DNS != nil {
			message = "The records are set, but can't be seen yet. Run the same command again in a few minutes."
		}
		if a.DNS != nil && slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.State == dnspub.StateWrong }) {
			message = "These names lead elsewhere. To replace their records, add --replace-records to the command."
		}
		return &waiting{message}
	}
	for !ready {
		writeRecords(r.say, unset(states))
		fmt.Fprintln(r.say)
		how, err := r.ask.choose("The names must lead to this server.", []choice{
			{"look", "I set the records myself: check again", ""},
			{"provider", "Set them through my DNS provider", ""},
			{"skip", "Install anyway, as when a proxy is in front of this server", ""},
		})
		if err != nil {
			return err
		}
		switch how {
		case "skip":
			return nil
		case "look":
			states, ready, err = r.look(ctx, needed)
		case "provider":
			if a.DNS, err = r.askProvider(); err != nil {
				return err
			}
			if err = a.Check(); err == nil {
				replace := slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.State == dnspub.StateWrong })
				if replace {
					answer, err := r.ask.choose("Some of these names lead elsewhere now.", []choice{{"yes", "Replace their records", ""}, {"no", "Leave them", ""}})
					if err != nil {
						return err
					}
					replace = answer == "yes"
				}
				states, ready, err = r.publish(ctx, needed, replace)
			}
			if err != nil {
				fmt.Fprintln(r.say, words(err))
				a.DNS, err = nil, nil
			}
		}
		if err != nil {
			return err
		}
	}
	fmt.Fprintln(r.say, "The names lead here.")
	return nil
}

func unset(states []dnspub.Status) []dnspub.Status {
	return slices.DeleteFunc(slices.Clone(states), func(s dnspub.Status) bool { return s.State == dnspub.StatePublished })
}

func (r *run) look(ctx context.Context, needed []dnspub.Record) ([]dnspub.Status, bool, error) {
	states, err := dnspub.LookupHosts(ctx, needed)
	if err != nil {
		return nil, false, fmt.Errorf("could not look up the names: %w", err)
	}
	return states, answers.Lead(r.o.Answers.Hosts(), states), nil
}

// publish sets the records at the provider and waits until they are there.
func (r *run) publish(ctx context.Context, needed []dnspub.Record, replace bool) ([]dnspub.Status, bool, error) {
	client, err := answers.HTTPClient(os.Getenv("EIGENPOST_EXTRA_CA"))
	if err != nil {
		return nil, false, err
	}
	fmt.Fprintln(r.say, "Setting the records…")
	if err := answers.Publish(ctx, client, *r.o.Answers.DNS, r.o.Answers.Hosts(), needed, replace); err != nil {
		var token *dnspub.TokenError
		if errors.As(err, &token) {
			return nil, false, &refused{"EIGENPOST_DNS_TOKEN", words(err)}
		}
		return nil, false, err
	}
	until := time.Now().Add(recordsWait)
	for {
		states, ready, err := r.look(ctx, needed)
		wrong := slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.State == dnspub.StateWrong })
		if err != nil || ready || r.o.SkipDNSCheck || wrong && !replace || time.Now().After(until) {
			return states, ready, err
		}
		select {
		case <-ctx.Done():
			return states, false, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// words is err for a person.
func words(err error) string {
	var token *dnspub.TokenError
	if errors.As(err, &token) {
		switch token.Problem {
		case dnspub.ProblemNoZone:
			return "The token doesn't reach the domain of these names."
		case dnspub.ProblemUnreachable:
			return "The DNS provider can't be reached."
		default:
			return "The DNS provider doesn't take this token."
		}
	}
	if no := asRefused(err); no != nil {
		return no.message
	}
	return err.Error()
}

func (r *run) askProvider() (*answers.DNS, error) {
	provider, err := r.ask.choose("DNS provider", []choice{
		{"cloudflare", "Cloudflare", ""}, {"hetzner", "Hetzner Cloud", ""}, {"route53", "Amazon Route 53", ""},
		{"digitalocean", "DigitalOcean", ""}, {"desec", "deSEC", ""}, {"rfc2136", "Another, with RFC 2136 updates", ""},
	})
	if err != nil {
		return nil, err
	}
	d := &answers.DNS{Provider: provider, Fields: map[string]string{}}
	type field struct{ name, question, usual string }
	fields, secret := []field(nil), "API token"
	switch provider {
	case "route53":
		fields = []field{{"accessKeyId", "Access key ID", ""}, {"region", "Region", "us-east-1"}}
		secret = "Secret access key"
	case "rfc2136":
		fields = []field{{"server", "Server (host:port)", ""}, {"keyName", "Key name", ""}, {"keyAlgorithm", "Key algorithm", "hmac-sha256"}}
		secret = "TSIG key"
	}
	for _, f := range fields {
		if d.Fields[f.name], err = r.ask.ask(f.question, f.usual); err != nil {
			return nil, err
		}
	}
	d.Token, err = r.ask.secret(secret)
	return d, err
}

// people answers the setup that goes on after the install: where the mail is, the administrator, who can sign in.
func (r *run) people(ctx context.Context) error {
	link, err := r.h.SetupLink()
	if err != nil || link == "" {
		return err // set up in a browser meanwhile, when there is no link
	}
	at, err := url.Parse(link)
	if err != nil {
		return err
	}
	c := newSetupClient(r.api, at.Host)
	said := ""
	for {
		st, err := c.state(ctx, at.Query().Get("code"))
		if err != nil {
			return err
		}
		r.report.Step = st.Step
		if st.Step == setup.StepSignIn {
			r.report.Step = "sign-in"
		}
		if r.ask != nil && st.Step != said {
			if title := map[string]string{setup.StepServer: "Mail server", setup.StepAdministrator: "Administrator", setup.StepSignIn: "Sign-in"}[st.Step]; title != "" && !(st.Bundled && st.Step == setup.StepServer) {
				r.ask.title(title)
			}
			said = st.Step
		}
		switch st.Step {
		case setup.StepDone:
			r.report.Step = ""
			return awaitAdmin(ctx, c)
		case setup.StepServer:
			err = r.server(ctx, c, st)
		case setup.StepAdministrator:
			err = r.administrator(ctx, c, st)
		case setup.StepSignIn:
			err = r.signIn(ctx, c, st)
		default:
			return fmt.Errorf("setup is at a step this command doesn't know: %s", st.Step)
		}
		if errors.Is(err, errOpen) {
			return r.handOver(at)
		}
		var no *refusal
		if err != nil && (r.ask == nil || !errors.As(err, &no)) {
			return err
		}
		if err != nil {
			fmt.Fprintln(r.say, no)
		}
	}
}

// errOpen is a step whose answer nobody gave.
var errOpen = errors.New("not answered")

// handOver leaves the rest to a person with a browser, with what is known already in the link.
func (r *run) handOver(link *url.URL) error {
	q := link.Query()
	if r.o.Admin != "" {
		q.Set("admin", r.o.Admin)
	}
	if r.o.SignIn != "" {
		q.Set("signin", r.o.SignIn)
	}
	link.RawQuery = q.Encode()
	r.report.Link = link.String()
	a, err := r.h.Answers()
	if err != nil {
		return err
	}
	if a.Kind == answers.KindMail {
		return &waiting{"Installed. The administrator opens this link and chooses their password there."}
	}
	return &waiting{"Installed. The administrator opens this link and signs in there with their mailbox."}
}

// server says where the mail is: here, or where the administrator's is.
func (r *run) server(ctx context.Context, c *setupClient, st setupState) error {
	if st.Bundled {
		if err := c.call(ctx, http.MethodPost, "/server", map[string]string{"kind": setup.ServerBundled}, nil); err != nil {
			return errors.New(err.Error()) // no answer changes it
		}
		return nil
	}
	body := map[string]any{"kind": setup.ServerExisting}
	switch {
	case r.o.IMAP != nil:
		body["imap"], body["smtp"] = r.o.IMAP, r.o.SMTP
	case r.o.Admin == "" && r.ask == nil:
		return errOpen
	default:
		if err := r.askAdmin("Your mail address"); err != nil {
			return err
		}
		_, body["domain"], _ = strings.Cut(r.o.Admin, "@")
	}
	fmt.Fprintln(r.say, "Looking for the mail server…")
	err := c.call(ctx, http.MethodPost, "/server", body, nil)
	if err == nil || r.ask == nil {
		return err
	}
	var no *refusal
	if !errors.As(err, &no) {
		return err
	}
	fmt.Fprintln(r.say, no)
	for _, s := range []struct {
		option, question string
		to               **endpointValue
	}{{"--imap", "IMAP server (host or host:port)", &r.o.IMAP}, {"--smtp", "SMTP server (host or host:port)", &r.o.SMTP}} {
		value, err := r.ask.ask(s.question, "")
		if err != nil {
			return err
		}
		e, err := endpoint(s.option, value)
		if err != nil {
			fmt.Fprintln(r.say, words(err))
			r.o.IMAP, r.o.SMTP = nil, nil
			return nil
		}
		*s.to = &e
	}
	return nil // tried on the next round
}

// askAdmin asks for the administrator's address unless it is known.
func (r *run) askAdmin(question string) error {
	for r.o.Admin == "" {
		typed, err := r.ask.ask(question, "")
		if err != nil {
			return err
		}
		r.o.Admin = typed
		if !isAddress(typed) {
			fmt.Fprintln(r.say, "Enter a full address, like you@example.org.")
			r.o.Admin = ""
		}
	}
	if !isAddress(r.o.Admin) {
		return &refused{"--admin", "not an address: " + r.o.Admin}
	}
	return nil
}

func isAddress(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s
}

func (r *run) administrator(ctx context.Context, c *setupClient, st setupState) error {
	if r.ask == nil && (r.o.Admin == "" || r.o.Password == "") {
		return errOpen
	}
	if err := r.askAdmin("Address"); err != nil {
		return err
	}
	for r.o.Password == "" {
		question := "Password"
		if st.PasswordMinLength > 0 {
			question = fmt.Sprintf("Password (at least %d characters)", st.PasswordMinLength)
		}
		typed, err := r.ask.secret(question)
		if err != nil {
			return err
		}
		if len([]rune(typed)) < st.PasswordMinLength {
			fmt.Fprintf(r.say, "Use at least %d characters.\n", st.PasswordMinLength)
			continue
		}
		if st.Bundled {
			again, err := r.ask.secret("Repeat password")
			if err != nil {
				return err
			}
			if again != typed {
				fmt.Fprintln(r.say, "The passwords differ.")
				continue
			}
		}
		r.o.Password = typed
	}
	err := c.call(ctx, http.MethodPost, "/administrator", map[string]string{"address": r.o.Admin, "password": r.o.Password}, nil)
	var no *refusal
	if errors.As(err, &no) {
		if no.Field == "" && (no.Code == "password_rejected" || no.Code == "invalid_credentials") {
			no.Field = "password"
		}
		if r.ask != nil {
			// Asked again: a wrong address alone keeps the password.
			if no.Field == "address" {
				r.o.Admin = ""
			} else {
				r.o.Password = ""
			}
			if no.Code == "invalid_credentials" {
				r.o.Admin = ""
			}
		}
	}
	return err
}

func (r *run) signIn(ctx context.Context, c *setupClient, st setupState) error {
	if r.o.SignIn == "" {
		if r.ask == nil {
			return &lacking{[]problem{{"--sign-in", "who can sign in: domains or anyone"}}}
		}
		here := "People on your domains"
		if st.Domain != nil {
			here = "People at " + *st.Domain
		}
		var err error
		if r.o.SignIn, err = r.ask.choose("Who can sign in?", []choice{{signInDomains, here, ""}, {signInAnyone, "Anyone with a mail account", ""}}); err != nil {
			return err
		}
	}
	err := c.call(ctx, http.MethodPost, "/sign-in", map[string]string{"signIn": r.o.SignIn}, nil)
	if r.ask != nil && err != nil {
		r.o.SignIn = ""
	}
	return err
}

// awaitAdmin waits until the admin app has taken setup's place.
func awaitAdmin(ctx context.Context, c *setupClient) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		err := c.call(ctx, http.MethodGet, "", nil, nil)
		var no *refusal
		if errors.As(err, &no) && no.Status == http.StatusNotFound {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("setup is done, but the admin app didn't start; see eigenpost status")
		case <-time.After(time.Second):
		}
	}
}

// outside adds what the install needs outside this server to the report.
func (r *run) outside(ctx context.Context) {
	a, err := r.h.Answers()
	if err != nil {
		r.report.Checks = []check{{Name: "names", Message: err.Error(), At: atServer}}
		return
	}
	r.report.addresses(a)
	fmt.Fprintln(r.say, "\nChecking the DNS records and connections…")
	r.report.outside(ctx, r.h, a)
	if r.report.State == "" && len(r.report.Records) > 0 {
		r.report.Message += " Some DNS records are still to be set."
	}
}

// steps shows only the names of the engine's steps.
type steps struct {
	out  io.Writer
	line []byte
}

func (s *steps) Write(p []byte) (int, error) {
	for _, b := range p {
		if b != '\n' {
			s.line = append(s.line, b)
			continue
		}
		if name, ok := strings.CutPrefix(string(s.line), "==> "); ok {
			fmt.Fprintln(s.out, "  "+name)
		}
		s.line = s.line[:0]
	}
	return len(p), nil
}
