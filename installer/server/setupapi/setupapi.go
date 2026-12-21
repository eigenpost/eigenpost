// Package setupapi serves the browser setup of a new install: the mail server,
// the first administrator and who the server is for. Nobody has a session yet:
// the one-time code's cookie opens every step.
package setupapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/access"
	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/eigenpost/eigenpost/installer/server/setup"
)

// Bundled is what setup asks of the bundled mail server.
type Bundled interface {
	Domains(ctx context.Context) ([]mailadmin.MoxDomain, error)
	DomainAdd(ctx context.Context, domain, accountName, localpart string) error
	CreateMailbox(ctx context.Context, address, password string) error
	EnsureSystemAddresses(ctx context.Context, domain string, deliverTo []string) error
}

// Auth is what setup asks of the auth service: signing the first
// administrator in, and out again when another setup was first.
type Auth interface {
	Login(ctx context.Context, req auth.LoginRequest) (auth.LoginResult, error)
	Logout(ctx context.Context, token string) error
}

// Setup is what the setup routes act on.
type Setup struct {
	State    *setup.Service
	Auth     Auth
	Settings *settings.Store
	// Bundled is the bundled mail server's administration and the server
	// people read mail from; nil without one.
	Bundled       Bundled
	BundledServer *config.Server
	// RefreshBundled reads the bundled server's domains again, so a new
	// one signs in at once.
	RefreshBundled func(ctx context.Context) error
	// Discover finds a domain's mail servers as sign-in does.
	Discover func(ctx context.Context, domain string) (config.Server, error)
	// FindSieve finds the Sieve server beside an IMAP host given outright,
	// nil for none.
	FindSieve func(ctx context.Context, imapHost string) *config.Endpoint
	// Test names the first of a server's parts that didn't answer, "" when all did.
	Test func(ctx context.Context, server config.Server) string
	// Access is the rules in force, to refuse a purpose that would shut the
	// administrator out.
	Access access.Evaluator
	// Config has the addresses of the admin app and the webmail in force.
	Config *config.Config
	// Limiter counts wrong codes, per client, as failed sign-ins are.
	Limiter       *auth.Limiter
	SecureCookies bool
	// Finished is called once setup is done.
	Finished func()
}

// Routes are the patterns New serves.
var Routes = []string{
	"GET /api/v1/setup",
	"POST /api/v1/setup/code",
	"POST /api/v1/setup/server",
	"POST /api/v1/setup/administrator",
	"POST /api/v1/setup/purpose",
}

// New serves setup.
func New(d Setup) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(Routes[0], d.get)
	mux.HandleFunc(Routes[1], d.code)
	mux.HandleFunc(Routes[2], d.withCode(d.server))
	mux.HandleFunc(Routes[3], d.withCode(d.administrator))
	mux.HandleFunc(Routes[4], d.withCode(d.purpose))
	return mux
}

func writeSetupNotNeeded(w http.ResponseWriter) {
	api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "not found"})
}

func writeSetupDone(w http.ResponseWriter) {
	api.WriteJSON(w, http.StatusConflict, map[string]any{"error": "setup_done", "message": "Setup is already done."})
}

func writeSetupCodeInvalid(w http.ResponseWriter) {
	api.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "setup_code_invalid", "message": "That code isn't right."})
}

// hasCookie reports whether the request carries a live setup cookie.
func (d Setup) hasCookie(r *http.Request) bool {
	c, err := r.Cookie(setup.CookieName)
	return err == nil && d.State.ValidCookie(c.Value)
}

func (d Setup) get(w http.ResponseWriter, r *http.Request) {
	st, err := d.State.State(r.Context())
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	step := st.Step
	// Every screen needs the code; a browser without it starts there.
	if step != setup.StepDone && !d.hasCookie(r) {
		step = setup.StepCode
	}
	// Only the bundled server's rule is known; a server Eigenpost didn't
	// install says no to a short password only when it is tried.
	var minLength any
	if d.Bundled != nil && st.Server != setup.ServerExisting {
		minLength = mailadmin.MoxPasswordMinLength
	}
	// Whose mail the server is for, when it isn't its own domains'.
	var domain any
	if step == setup.StepPurpose && st.Server == setup.ServerExisting {
		address, err := d.State.AdministratorAddress(r.Context())
		if err != nil {
			api.WriteInternalError(w, r, err)
			return
		}
		domain = domainOf(address)
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{
		"needed": step != setup.StepDone, "step": step, "bundled": d.Bundled != nil,
		"passwordMinLength": minLength, "domain": domain,
	})
}

func domainOf(address string) string {
	_, domain, _ := strings.Cut(address, "@")
	return domain
}

func (d Setup) code(w http.ResponseWriter, r *http.Request) {
	if !d.State.Needed() {
		writeSetupNotNeeded(w)
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	attempt, wait, ok := d.Limiter.Acquire(auth.ClientKey(api.ClientIP(r)))
	if !ok {
		api.WriteTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
		return
	}
	if !d.State.CheckCode(body.Code) {
		// The attempt stays counted.
		writeSetupCodeInvalid(w)
		return
	}
	attempt.Release()
	if err := d.State.CodeGiven(r.Context()); err != nil && !errors.Is(err, setup.ErrDone) {
		api.WriteInternalError(w, r, err)
		return
	}
	value, expires := d.State.Cookie()
	http.SetCookie(w, &http.Cookie{
		Name: setup.CookieName, Value: value, Path: "/api/v1/setup", Expires: expires, MaxAge: int(setup.CookieLife.Seconds()),
		HttpOnly: true, Secure: d.SecureCookies, SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// withCode lets through only a browser that gave the code, while setup is on.
func (d Setup) withCode(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !d.State.Needed() {
			writeSetupNotNeeded(w)
			return
		}
		if !d.hasCookie(r) {
			writeSetupCodeInvalid(w)
			return
		}
		next(w, r)
	}
}

func (d Setup) server(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind   string             `json:"kind"`
		Domain string             `json:"domain"`
		IMAP   *settings.Endpoint `json:"imap"`
		SMTP   *settings.Endpoint `json:"smtp"`
	}
	if !api.DecodeStrictJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	var server config.Server
	switch body.Kind {
	case setup.ServerBundled:
		if d.Bundled == nil || d.BundledServer == nil {
			api.WriteInvalid(w, "kind", "There's no bundled mail server here.")
			return
		}
		server = *d.BundledServer
	case setup.ServerExisting:
		var ok bool
		if server, ok = d.existing(w, r, body.Domain, body.IMAP, body.SMTP); !ok {
			return
		}
	default:
		api.WriteInvalid(w, "kind", "kind must be bundled or existing")
		return
	}
	if err := d.State.ChooseServer(r.Context(), body.Kind); err != nil {
		if errors.Is(err, setup.ErrDone) {
			writeSetupDone(w)
			return
		}
		api.WriteInternalError(w, r, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, api.ServerJSON(server))
}

// existing finds or checks the server Eigenpost didn't install, tests it and
// makes it the default; false after answering.
func (d Setup) existing(w http.ResponseWriter, r *http.Request, domain string, imap, smtp *settings.Endpoint) (config.Server, bool) {
	var server config.Server
	switch {
	case imap != nil || smtp != nil:
		if imap == nil || smtp == nil {
			api.WriteInvalid(w, "smtp", "Give both the IMAP and the SMTP server.")
			return config.Server{}, false
		}
		var err error
		if server, err = (settings.Server{IMAP: *imap, SMTP: *smtp}).Check("setup", ""); err != nil {
			api.WriteSettingError(w, r, err)
			return config.Server{}, false
		}
		if d.FindSieve != nil {
			server.Sieve = d.FindSieve(r.Context(), server.IMAP.Host)
		}
	case strings.TrimSpace(domain) != "":
		name, err := config.NewMailDomain(domain)
		if err != nil || strings.HasPrefix(name, "*") {
			api.WriteInvalid(w, "domain", "That isn't a domain.")
			return config.Server{}, false
		}
		server, err = d.Discover(r.Context(), name)
		switch {
		case api.DiscoveredNothing(r.Context(), err):
			slog.Default().InfoContext(r.Context(), "setup: no mail server found", "domain", name, "error", err)
			api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "No mail server was found for that domain."})
			return config.Server{}, false
		case err != nil:
			api.WriteInternalError(w, r, err)
			return config.Server{}, false
		}
	default:
		api.WriteInvalid(w, "domain", "Give the domain, or the IMAP and SMTP servers.")
		return config.Server{}, false
	}
	if which := d.Test(r.Context(), server); which != "" {
		api.WriteUnreachable(w, which)
		return config.Server{}, false
	}
	value := settings.MailServers{Default: &settings.Server{}, Domains: []settings.DomainServer{}}
	*value.Default = settings.ServerOf(server)
	body, err := json.Marshal(value)
	if err != nil {
		api.WriteInternalError(w, r, err)
		return config.Server{}, false
	}
	// Setup has no administrator yet to name as the one who set it.
	if _, err := d.Settings.Put(r.Context(), config.KeyMailServers, body, ""); err != nil {
		api.WriteSettingError(w, r, err)
		return config.Server{}, false
	}
	return server, true
}

// loginFailed carries a sign-in's answer out of the setup step.
type loginFailed struct {
	result auth.LoginResult
	err    error
}

func (e *loginFailed) Error() string { return e.err.Error() }
func (e *loginFailed) Unwrap() error { return e.err }

func (d Setup) administrator(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address  string `json:"address"`
		Password string `json:"password"` // never logged
	}
	if !api.DecodeStrictJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	address, err := config.NormalizeAddress(body.Address)
	if err != nil {
		api.WriteInvalid(w, "address", "That isn't an address.")
		return
	}
	if body.Password == "" {
		api.WriteInvalid(w, "password", "password is required")
		return
	}
	st, err := d.State.State(r.Context())
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	if st.Server == "" {
		api.WriteInvalid(w, "server", "Choose the mail server first.")
		return
	}
	var result auth.LoginResult
	signOut := func(ctx context.Context) {
		if err := d.Auth.Logout(ctx, result.Session.Token); err != nil {
			slog.Default().ErrorContext(ctx, "setup: ending the session the password was tried with failed", "error", err)
		}
	}
	err = d.State.Administrator(r.Context(), func(ctx context.Context) (string, error) {
		if st.Server == setup.ServerBundled {
			if err := d.createMailbox(ctx, address, body.Password); err != nil {
				return "", err
			}
		}
		res, err := d.Auth.Login(ctx, auth.LoginRequest{Email: address, Password: body.Password, ClientIP: api.ClientIP(r), Host: r.Host})
		if err != nil {
			return "", &loginFailed{result: res, err: err}
		}
		result = res
		return res.Session.UserID, nil
	}, signOut)
	var rejected *mailadmin.ErrRejected
	var login *loginFailed
	var unknown *unknownDomain
	var answer *api.AuthAnswer
	switch {
	case err == nil:
		// The sign-in only proved the password: they sign in to the admin app themselves.
		signOut(r.Context())
		w.WriteHeader(http.StatusNoContent)
	case errors.As(err, &unknown):
		api.WriteInvalid(w, "address", unknown.Error())
	case errors.As(err, &answer) && answer.Status == http.StatusOK:
		api.WriteInvalid(w, "address", "This mailbox already has a second factor in Eigenpost. Use another one.")
	case errors.Is(err, setup.ErrDone):
		writeSetupDone(w)
	case errors.As(err, &login):
		api.WriteLoginOutcome(w, login.result, login.err, d.SecureCookies)
	case errors.As(err, &rejected):
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "password_rejected", "message": rejected.Reason})
	default:
		api.WriteMailAdminError(w, r, err)
	}
}

// unknownDomain is an address at a domain the bundled server doesn't have.
type unknownDomain struct {
	domain string
	served []string
}

func (e *unknownDomain) Error() string {
	return fmt.Sprintf("The mail server doesn't have %s. It has %s.", e.domain, strings.Join(e.served, ", "))
}

// createMailbox makes the first administrator's mailbox on the bundled
// server, and its domain when the server has none yet. A mailbox
// already there, as after an interrupted setup, is signed in to as it is.
func (d Setup) createMailbox(ctx context.Context, address, password string) error {
	domain := domainOf(address)
	domains, err := d.Bundled.Domains(ctx)
	if err != nil {
		return err
	}
	served := make([]string, 0, len(domains))
	for _, d := range domains {
		served = append(served, d.Name)
	}
	switch {
	case slices.Contains(served, domain):
	case len(served) > 0:
		return &unknownDomain{domain: domain, served: served}
	default:
		if err := d.Bundled.DomainAdd(ctx, domain, "postmaster@"+domain, "postmaster"); err != nil {
			return err
		}
	}
	if err := d.Bundled.CreateMailbox(ctx, address, password); err != nil && !errors.Is(err, mailadmin.ErrAddressTaken) {
		return err
	}
	// The mailbox works without them, and the admin app shows what is missing.
	if err := d.Bundled.EnsureSystemAddresses(ctx, domain, []string{address}); err != nil {
		slog.Default().WarnContext(ctx, "setup: the domain's system addresses couldn't be set up", "domain", domain, "error", err)
	}
	if d.RefreshBundled != nil {
		if err := d.RefreshBundled(ctx); err != nil {
			return err
		}
	}
	return nil
}

// The purposes: mail for the organization, or a webmail for anyone.
const (
	purposeOwn    = "own"
	purposeAnyone = "anyone"
)

// purpose sets who may sign in, by what the server is for, and ends setup. It
// answers where the admin app and the webmail are.
func (d Setup) purpose(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Purpose string `json:"purpose"`
	}
	if !api.DecodeStrictJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	if body.Purpose != purposeOwn && body.Purpose != purposeAnyone {
		api.WriteInvalid(w, "purpose", "purpose must be own or anyone")
		return
	}
	ctx := r.Context()
	st, err := d.State.State(ctx)
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	switch st.Step {
	case setup.StepPurpose:
	case setup.StepDone:
		writeSetupDone(w)
		return
	default:
		api.WriteInvalid(w, "administrator", "Create the administrator first.")
		return
	}
	administrator, err := d.State.AdministratorAddress(ctx)
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	// The access setting is always of this shape.
	rules, _ := d.Settings.All()[config.KeyAccess].Value.(settings.Access)
	domain := ""
	if st.Server == setup.ServerExisting {
		domain = domainOf(administrator)
	}
	rules.Rules = signInRules(rules.Rules, body.Purpose == purposeAnyone, domain)
	value, err := json.Marshal(rules)
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	parsed, blocklist, domains, err := d.Settings.ParseAccess(value)
	if err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	if !d.Access.WithRules(parsed).WithBlocklist(blocklist).WithDomains(domains).SignIn(ctx, administrator, "") {
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "signin_locks_you_out", "message": "The rules in the operator file would then stop " + administrator + " signing in.",
		})
		return
	}
	// Setup has no administrator signed in to name as the one who set these.
	if _, err := d.Settings.Put(ctx, config.KeyAccess, value, ""); err != nil {
		api.WriteSettingError(w, r, err)
		return
	}
	if len(d.Config.AdminHosts()) == 0 {
		// Whatever brings people here goes on to the admin app, which answers only at addresses it knows.
		value, err := json.Marshal(settings.AdminHosts{Hosts: []string{hostOnly(r.Host)}})
		if err != nil {
			api.WriteInternalError(w, r, err)
			return
		}
		if _, err := d.Settings.Put(ctx, config.KeyAdminHosts, value, ""); err != nil {
			api.WriteSettingError(w, r, err)
			return
		}
	}
	if err := d.State.Finish(ctx); err != nil && !errors.Is(err, setup.ErrDone) {
		api.WriteInternalError(w, r, err)
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"admin": d.adminAddress(r), "webmail": api.OrNull(d.Config.Webmail())})
	d.Finished()
}

// signInRules lets anyone sign in, or only the server's own domains and, for a
// server Eigenpost didn't install, domain. What a rule already says apart from
// everyone else stays.
func signInRules(rules []settings.AccessRule, anyone bool, domain string) []settings.AccessRule {
	i := slices.IndexFunc(rules, func(r settings.AccessRule) bool { return r.Match == config.AccessAll })
	if i < 0 {
		return rules
	}
	everyone := rules[i]
	out := make([]settings.AccessRule, 0, len(rules)+1)
	for _, r := range rules {
		switch {
		case r.Match == domain && !anyone:
			continue // added below
		case r.Match == config.AccessOwn:
			r.SignIn = true
		case r.SignIn == everyone.SignIn:
			r.SignIn = anyone
		}
		if r.Match == config.AccessAll && domain != "" && !anyone {
			out = append(out, settings.AccessRule{Match: domain, SignIn: true, AddAccount: everyone.AddAccount})
		}
		out = append(out, r)
	}
	return out
}

// adminAddress is where the admin app will answer: here when this is one of
// its addresses, else its first.
func (d Setup) adminAddress(r *http.Request) string {
	scheme := "https://"
	if !d.SecureCookies {
		scheme = "http://"
	}
	hosts := d.Config.AdminHosts()
	if len(hosts) == 0 || d.Config.IsAdminHost(r.Host) {
		return scheme + r.Host
	}
	if strings.Contains(hosts[0], ":") {
		return scheme + "[" + hosts[0] + "]"
	}
	return scheme + hosts[0]
}

// hostOnly is a Host header without its port, or an IPv6 address's brackets.
func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}
