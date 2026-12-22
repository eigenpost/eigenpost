package preinstall

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"sync"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/dnspub"
	"github.com/eigenpost/eigenpost/installer/server/answers"
	"github.com/eigenpost/eigenpost/installer/server/setup"
)

// The steps before the ones package setup has.
const (
	stepChoose    = "choose"
	stepAddresses = "addresses"
	stepInstall   = "install"
)

// page is the setup before the install. All it knows is here: opened again, it starts at the first answer.
type page struct {
	code      string
	addresses []netip.Addr
	// private says that the server's own address isn't the one the internet reaches it at.
	private    bool
	portsTaken bool
	secure     bool
	limiter    *auth.Limiter
	service    *http.Client
	dns        dnsProviders
	logger     *slog.Logger
	// session is the cookie of a browser that gave the code.
	session string

	mu     sync.Mutex
	chosen *answers.Answers
}

// dnsProviders sets records at a DNS provider, and looks them up; tests have their own.
type dnsProviders interface {
	publish(ctx context.Context, d answers.DNS, hosts []string, needed []dnspub.Record, replace bool) error
	lookup(ctx context.Context, needed []dnspub.Record) ([]dnspub.Status, error)
}

type providers struct{ client *http.Client }

func (p providers) publish(ctx context.Context, d answers.DNS, hosts []string, needed []dnspub.Record, replace bool) error {
	conf := config.DNS{Provider: d.Provider, Fields: d.Fields}
	reach, err := dnspub.CheckToken(ctx, conf, d.Token, p.client, hosts)
	if err != nil {
		return err
	}
	if len(reach.Missing) > 0 {
		return &dnspub.TokenError{Problem: dnspub.ProblemNoZone}
	}
	prov, err := dnspub.New(conf, d.Token, p.client)
	if err != nil {
		return err
	}
	_, err = dnspub.PublishHosts(ctx, prov, needed, replace)
	return err
}

func (providers) lookup(ctx context.Context, needed []dnspub.Record) ([]dnspub.Status, error) {
	return dnspub.LookupHosts(ctx, needed)
}

func (p *page) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/setup", p.get)
	mux.HandleFunc("POST /api/v1/setup/code", p.enter)
	mux.HandleFunc("POST /api/v1/setup/answers", p.entered(p.answer))
	mux.HandleFunc("GET /api/v1/setup/addresses", p.entered(p.records))
	mux.HandleFunc("POST /api/v1/setup/addresses", p.entered(p.publish))
	mux.HandleFunc("GET /api/v1/setup/install", p.entered(p.progress))
	mux.HandleFunc("POST /api/v1/setup/install", p.entered(p.install))
}

func (p *page) hasSession(r *http.Request) bool {
	c, err := r.Cookie(setup.CookieName)
	return err == nil && subtle.ConstantTimeCompare([]byte(c.Value), []byte(p.session)) == 1
}

func (p *page) entered(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !p.hasSession(r) {
			api.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "setup_code_invalid", "message": "That code isn't right."})
			return
		}
		next(w, r)
	}
}

func (p *page) enter(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code string `json:"code"`
	}
	if !api.DecodeJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	attempt, wait, ok := p.limiter.Acquire(auth.ClientKey(api.ClientIP(r)))
	if !ok {
		api.WriteTooManyAttempts(w, &auth.ErrTooManyAttempts{RetryAfter: wait})
		return
	}
	if !setup.SameCode(body.Code, p.code) {
		// The attempt stays counted.
		api.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "setup_code_invalid", "message": "That code isn't right."})
		return
	}
	attempt.Release()
	http.SetCookie(w, &http.Cookie{
		Name: setup.CookieName, Value: p.session, Path: "/api/v1/setup",
		HttpOnly: true, Secure: p.secure, SameSite: http.SameSiteStrictMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

// get answers as setup at the admin app's address does, with what these steps need beside it.
func (p *page) get(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"needed": true, "step": setup.StepCode, "bundled": false, "passwordMinLength": nil, "domain": nil}
	if p.hasSession(r) {
		chosen := p.answers()
		out["step"] = stepChoose
		if chosen != nil {
			out["step"] = stepAddresses
			op, err := p.operation(r.Context())
			if err != nil {
				api.WriteInternalError(w, r, err)
				return
			}
			if op != nil {
				out["step"] = stepInstall
			}
			// The secret stays here.
			chosen.DNS = nil
		}
		out["before"] = map[string]any{"answers": chosen, "private": p.private, "portsTaken": p.portsTaken}
	}
	api.WriteJSON(w, http.StatusOK, out)
}

// answers is a copy of what was chosen, nil before.
func (p *page) answers() *answers.Answers {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.chosen == nil {
		return nil
	}
	a := *p.chosen
	return &a
}

func (p *page) answer(w http.ResponseWriter, r *http.Request) {
	var a answers.Answers
	if !api.DecodeStrictJSON(w, r, &a, api.InvalidRequestBody) {
		return
	}
	// The provider has its own request, once there are names to reach.
	a.DNS = nil
	if err := a.Check(); err != nil {
		writeRefused(w, r, err)
		return
	}
	if a.Kind == answers.KindMail && p.portsTaken {
		api.WriteInvalid(w, "kind", "Another web server uses port 80 or 443.")
		return
	}
	p.mu.Lock()
	p.chosen = &a
	p.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func writeRefused(w http.ResponseWriter, r *http.Request, err error) {
	var refused *answers.FieldError
	if !errors.As(err, &refused) {
		api.WriteInternalError(w, r, err)
		return
	}
	api.WriteInvalid(w, refused.Field, refused.Message)
}

// needed is the address record of each name.
func (p *page) needed(a answers.Answers) []dnspub.Record {
	addrs := p.addresses
	if ip, err := netip.ParseAddr(a.PublicIP); err == nil {
		addrs = []netip.Addr{ip}
	}
	return dnspub.Addresses(a.Hosts(), addrs)
}

// lead reports whether each of hosts leads to this server and nowhere else. An IPv6 address nobody set a
// record for doesn't count: the server then goes without.
func lead(hosts []string, states []dnspub.Status) bool {
	for _, host := range hosts {
		if !slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.Name == host && s.State == dnspub.StatePublished }) ||
			slices.ContainsFunc(states, func(s dnspub.Status) bool { return s.Name == host && s.State == dnspub.StateWrong }) {
			return false
		}
	}
	return true
}

func writeNotYet(w http.ResponseWriter, message string) {
	api.WriteJSON(w, http.StatusConflict, map[string]any{"error": "not_ready", "message": message})
}

// look answers the records of the names as they are now.
func (p *page) look(ctx context.Context) (states []dnspub.Status, ready bool, err error) {
	a := p.answers()
	if a == nil {
		return nil, false, nil
	}
	states, err = p.dns.lookup(ctx, p.needed(*a))
	return states, err == nil && lead(a.Hosts(), states), err
}

func (p *page) records(w http.ResponseWriter, r *http.Request) {
	states, ready, err := p.look(r.Context())
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	if states == nil {
		writeNotYet(w, "No names yet.")
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{"records": states, "ready": ready})
}

func (p *page) publish(w http.ResponseWriter, r *http.Request) {
	var body struct {
		answers.DNS
		Replace bool `json:"replace"`
	}
	if !api.DecodeStrictJSON(w, r, &body, api.InvalidRequestBody) {
		return
	}
	a := p.answers()
	if a == nil {
		writeNotYet(w, "No names yet.")
		return
	}
	a.DNS = &body.DNS
	if err := a.Check(); err != nil {
		writeRefused(w, r, err)
		return
	}
	if err := p.dns.publish(r.Context(), *a.DNS, a.Hosts(), p.needed(*a), body.Replace); err != nil {
		p.logger.Warn("could not set the records", "provider", a.DNS.Provider, "error", err)
		problem := "write"
		var token *dnspub.TokenError
		if errors.As(err, &token) {
			problem = token.Problem
		}
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "dns_token_failed", "problem": problem, "message": "The DNS provider didn't set the records.",
		})
		return
	}
	p.mu.Lock()
	p.chosen = a
	p.mu.Unlock()
	p.records(w, r)
}

// operation is the root service's last one.
type operation struct {
	State string `json:"state"`
	Step  string `json:"step"`
	Error string `json:"error"`
}

func (p *page) operation(ctx context.Context) (*operation, error) {
	var status struct {
		Operation *struct {
			Kind string `json:"kind"`
			operation
		} `json:"operation"`
	}
	if err := p.ask(ctx, http.MethodGet, "/v1/status", nil, &status); err != nil {
		return nil, err
	}
	if status.Operation == nil || status.Operation.Kind != "install" {
		return nil, nil
	}
	return &status.Operation.operation, nil
}

// refusal is the root service saying no.
type refusal struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

func (r *refusal) Error() string { return r.Code + ": " + r.Message }

func (p *page) ask(ctx context.Context, method, path string, body, out any) error {
	var sent io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		sent = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://eigenpost"+path, sent)
	if err != nil {
		return err
	}
	res, err := p.service.Do(req)
	if err != nil {
		return fmt.Errorf("the eigenpost service: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		var no refusal
		if err := json.NewDecoder(res.Body).Decode(&no); err != nil {
			return fmt.Errorf("the eigenpost service answered %s", res.Status)
		}
		return &no
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

func (p *page) install(w http.ResponseWriter, r *http.Request) {
	_, ready, err := p.look(r.Context())
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	if !ready {
		writeNotYet(w, "The names don't lead to this server yet.")
		return
	}
	var no *refusal
	if err := p.ask(r.Context(), http.MethodPost, "/v1/install", p.answers(), nil); errors.As(err, &no) {
		api.WriteJSON(w, http.StatusConflict, map[string]any{"error": no.Code, "message": no.Message})
		return
	} else if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	p.progress(w, r)
}

// progress is how far the install is, and where setup goes on: this page ends once the new services take its
// ports. With a web server of the operator's own in front, what that must pass on too.
func (p *page) progress(w http.ResponseWriter, r *http.Request) {
	a := p.answers()
	if a == nil {
		writeNotYet(w, "Nothing is being installed.")
		return
	}
	op, err := p.operation(r.Context())
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}
	forwards := []map[string]string{}
	if p.portsTaken {
		forwards = append(forwards,
			map[string]string{"host": a.WebHost(), "to": "http://127.0.0.1:8090"},
			map[string]string{"host": a.AdminHost, "to": "http://127.0.0.1:8091"})
	}
	api.WriteJSON(w, http.StatusOK, map[string]any{
		"operation": op, "next": "https://" + a.AdminHost + "/setup?code=" + p.code, "forwards": forwards,
	})
}
