// Package provider signs people in through Google and Microsoft: the OAuth
// code flow with PKCE, renewing access tokens from the stored grant, and
// telling from an address which provider its mail is at. Mail itself still
// goes over IMAP and SMTP, signed in with XOAUTH2 and the access token.
package provider

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"golang.org/x/oauth2"
)

// Names of the providers, as the operator config and the API spell them.
const (
	Google    = config.ProviderGoogle
	Microsoft = config.ProviderMicrosoft
)

// CalendarScope is Google's scope for the person's calendars. It is asked for with mail,
// but mail never needs it: a person may decline it and still sign in.
const CalendarScope = "https://www.googleapis.com/auth/calendar"

// Features a person allows at first use, never at sign-in, so declining one never costs mail.
const (
	FeatureCalendar  = "calendar"
	FeatureAutoReply = "autoReply"
	FeatureContacts  = "contacts"
	FeatureFilters   = "filters"
)

// Scopes a feature adds to the mail scopes, at first use.
const (
	// GmailSettingsScope reads and writes Gmail's settings: the auto-reply and the filters.
	GmailSettingsScope = "https://www.googleapis.com/auth/gmail.settings.basic"
	// GraphMailboxSettingsScope reads and writes an Outlook mailbox's settings: the auto-reply and the inbox rules.
	GraphMailboxSettingsScope = "https://graph.microsoft.com/MailboxSettings.ReadWrite"
	// GoogleContactsScope reads and writes Google contacts over CardDAV.
	GoogleContactsScope = "https://www.googleapis.com/auth/carddav"
	// GraphMailReadBasicScope lists an Outlook mailbox's folders, which the inbox rules name by id.
	GraphMailReadBasicScope = "https://graph.microsoft.com/Mail.ReadBasic"
)

// FeatureScope is the scope feature needs at provider, space-separated when it needs several, "" when
// the provider has none for it.
func FeatureScope(provider, feature string) string {
	switch provider + " " + feature {
	case Google + " " + FeatureCalendar:
		return CalendarScope
	case Google + " " + FeatureAutoReply, Google + " " + FeatureFilters:
		return GmailSettingsScope
	case Google + " " + FeatureContacts:
		return GoogleContactsScope
	case Microsoft + " " + FeatureAutoReply:
		return GraphMailboxSettingsScope
	case Microsoft + " " + FeatureFilters:
		return GraphMailboxSettingsScope + " " + GraphMailReadBasicScope
	}
	return ""
}

// FeatureResource is the resource whose token feature's API takes at provider.
func FeatureResource(provider, feature string) Resource {
	switch provider + " " + feature {
	case Microsoft + " " + FeatureAutoReply:
		return ResourceGraph
	case Microsoft + " " + FeatureFilters:
		return ResourceGraphMail
	}
	return ResourceMail
}

// Resource is what an access token is for. Google's one token serves its mail and its APIs alike;
// Microsoft issues one per resource, so Graph needs a token of its own beside the mail one.
type Resource string

const (
	// ResourceMail is IMAP and SMTP, and at Google its APIs too.
	ResourceMail Resource = ""
	// ResourceGraph is Microsoft Graph, for the mailbox's settings.
	ResourceGraph Resource = "graph"
	// ResourceGraphMail is Microsoft Graph for the mailbox's settings and its folders: a token of its
	// own, since a grant may hold the settings' scope without the folders'.
	ResourceGraphMail Resource = "graph-mail"
)

// HasScope reports whether scopes, space-separated as a grant keeps them, include want: every one
// of want's, when it names several.
func HasScope(scopes, want string) bool {
	have, wanted := strings.Fields(scopes), strings.Fields(want)
	for _, w := range wanted {
		if !slices.ContainsFunc(have, func(s string) bool { return strings.EqualFold(s, w) }) {
			return false
		}
	}
	return len(wanted) > 0
}

// Endpoint is one of a provider's mail servers.
type Endpoint struct {
	Host string
	Port int
	TLS  imap.TLSMode
}

// Mail is where a provider's mailboxes are. The hosts are fixed and known,
// so they aren't looked up by discovery.
type Mail struct {
	IMAP Endpoint
	SMTP Endpoint
}

var (
	// ErrInvalidGrant means the provider refused the grant or the code: the
	// person withdrew access, the grant expired, or the code was used or
	// too old. Only signing in again helps.
	ErrInvalidGrant = errors.New("provider: the grant is no longer valid")
	// ErrUnavailable means the provider couldn't be reached or failed; the
	// grant may well still be good.
	ErrUnavailable = errors.New("provider: unavailable")
	// ErrScopeMissing means the person signed in but didn't give mail
	// access.
	ErrScopeMissing = errors.New("provider: mail access was not granted")
	// ErrAccessNeeded means the grant doesn't cover a feature beyond mail: the
	// person allows it at first use, and mail works either way.
	ErrAccessNeeded = errors.New("provider: access to this feature was not allowed")
	// ErrIdentity means the ID token didn't say who signed in in a way
	// that can be trusted: no verified address, or not for this sign-in.
	ErrIdentity = errors.New("provider: the sign-in did not name a usable address")
)

// Provider is one configured sign-in provider.
type Provider struct {
	name   string
	oauth  oauth2.Config
	mail   Mail
	client *http.Client
	// mailScopes are the scopes without which mail can't be read or sent.
	mailScopes []string
}

// Option changes how a Provider is built, for tests.
type Option func(*Provider)

// WithEndpoint replaces the provider's authorize and token addresses.
func WithEndpoint(authURL, tokenURL string) Option {
	return func(p *Provider) {
		p.oauth.Endpoint = oauth2.Endpoint{AuthURL: authURL, TokenURL: tokenURL, AuthStyle: oauth2.AuthStyleInParams}
	}
}

// WithHTTPClient replaces the client the token requests go through.
func WithHTTPClient(c *http.Client) Option {
	return func(p *Provider) { p.client = c }
}

// requestTimeout bounds one token request, so a provider that stops
// answering can't hold a sign-in or a mail connection waiting.
const requestTimeout = 20 * time.Second

// New builds the provider the operator registered.
func New(cfg config.Provider, opts ...Option) (*Provider, error) {
	p := &Provider{
		name:   cfg.Name,
		client: &http.Client{Timeout: requestTimeout},
		oauth:  oauth2.Config{ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret},
	}
	switch cfg.Name {
	case Google:
		p.oauth.Endpoint = oauth2.Endpoint{
			AuthURL:   "https://accounts.google.com/o/oauth2/v2/auth",
			TokenURL:  "https://oauth2.googleapis.com/token",
			AuthStyle: oauth2.AuthStyleInParams,
		}
		p.oauth.Scopes = []string{"openid", "email", "https://mail.google.com/", CalendarScope}
		p.mailScopes = []string{"https://mail.google.com/"}
		p.mail = Mail{
			IMAP: Endpoint{Host: "imap.gmail.com", Port: 993, TLS: imap.TLSModeTLS},
			SMTP: Endpoint{Host: "smtp.gmail.com", Port: 465, TLS: imap.TLSModeTLS},
		}
	case Microsoft:
		tenant := cfg.Tenant
		if tenant == "" {
			tenant = config.DefaultMicrosoftTenant
		}
		base := "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/"
		p.oauth.Endpoint = oauth2.Endpoint{AuthURL: base + "authorize", TokenURL: base + "token", AuthStyle: oauth2.AuthStyleInParams}
		p.oauth.Scopes = []string{"openid", "email", "offline_access",
			"https://outlook.office.com/IMAP.AccessAsUser.All", "https://outlook.office.com/SMTP.Send"}
		p.mailScopes = []string{"https://outlook.office.com/IMAP.AccessAsUser.All", "https://outlook.office.com/SMTP.Send"}
		p.mail = Mail{
			IMAP: Endpoint{Host: "outlook.office365.com", Port: 993, TLS: imap.TLSModeTLS},
			SMTP: Endpoint{Host: "smtp.office365.com", Port: 587, TLS: imap.TLSModeStartTLS},
		}
	default:
		return nil, fmt.Errorf("provider: unknown provider %q", cfg.Name)
	}
	if cfg.ClientID == "" || cfg.ClientSecret == "" {
		return nil, fmt.Errorf("provider: %s: the client id and secret are required", cfg.Name)
	}
	for _, opt := range opts {
		opt(p)
	}
	return p, nil
}

// Name is Google or Microsoft.
func (p *Provider) Name() string { return p.name }

// Mail is the provider's fixed IMAP and SMTP servers.
func (p *Provider) Mail() Mail { return p.mail }

// NewState returns a random value for a flow's state or nonce.
func NewState() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("provider: random state: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// NewVerifier returns a PKCE code verifier.
func NewVerifier() string { return oauth2.GenerateVerifier() }

// AuthOption changes the sign-in address AuthCodeURL builds.
type AuthOption func(p *Provider, opts []oauth2.AuthCodeOption) []oauth2.AuthCodeOption

// ForceConsent asks Google to show its consent screen even to someone who
// agreed before: Google only hands out a refresh token with consent, so a
// sign-in that has no stored grant to fall back on needs it. Microsoft
// always gives one and ignores this.
func ForceConsent() AuthOption {
	return func(p *Provider, opts []oauth2.AuthCodeOption) []oauth2.AuthCodeOption {
		if p.name != Google {
			return opts
		}
		return append(opts, oauth2.SetAuthURLParam("prompt", "consent"))
	}
}

// IncludeGrantedScopes asks Google to add what this flow asks for to what the person granted
// before, so a grant that gains calendar access keeps mail access. Microsoft ignores it.
func IncludeGrantedScopes() AuthOption {
	return func(p *Provider, opts []oauth2.AuthCodeOption) []oauth2.AuthCodeOption {
		if p.name != Google {
			return opts
		}
		return append(opts, oauth2.SetAuthURLParam("include_granted_scopes", "true"))
	}
}

// AskAlso adds scopes to what the sign-in asks for, such as a feature's at first use.
func AskAlso(scopes ...string) AuthOption {
	return func(p *Provider, opts []oauth2.AuthCodeOption) []oauth2.AuthCodeOption {
		asked := strings.Join(p.oauth.Scopes, " ")
		for _, s := range strings.Fields(strings.Join(scopes, " ")) {
			if !HasScope(asked, s) {
				asked += " " + s
			}
		}
		return append(opts, oauth2.SetAuthURLParam("scope", asked))
	}
}

// AuthCodeURL is the provider's sign-in address for one flow: state and
// nonce tie the answer to it, verifier is its PKCE secret (only its hash
// goes in the address), loginHint is the address the person typed, if any,
// and redirect is the callback registered for this webmail host.
func (p *Provider) AuthCodeURL(state, verifier, nonce, loginHint, redirect string, extra ...AuthOption) string {
	opts := []oauth2.AuthCodeOption{
		oauth2.S256ChallengeOption(verifier),
		oauth2.SetAuthURLParam("nonce", nonce),
		oauth2.SetAuthURLParam("redirect_uri", redirect),
	}
	if loginHint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", loginHint))
	}
	if p.name == Google {
		opts = append(opts, oauth2.AccessTypeOffline)
	}
	for _, o := range extra {
		opts = o(p, opts)
	}
	return p.oauth.AuthCodeURL(state, opts...)
}

// Grant is what a finished sign-in gives.
type Grant struct {
	// RefreshToken is the long-lived grant to store sealed. Empty when the
	// provider gave none: Google, to someone who consented before, unless
	// the flow asked again (ForceConsent).
	RefreshToken string
	// AccessToken and Expiry let the caller prove the address with an IMAP
	// sign-in straight away.
	AccessToken string
	Expiry      time.Time
	// Address is the signed-in address from the ID token, lower-cased. It is
	// only a claim until the mail server accepts the access token for it.
	Address string
	// Scopes are the scopes the grant holds, space-separated: what the answer
	// named, else what was asked for, which a provider that names none granted.
	Scopes string
}

// Exchange trades the callback's code for a grant. verifier and nonce are
// the flow's; redirect must be the address AuthCodeURL was given. The ID
// token's nonce must match, and its address must be one the provider stands
// behind (ErrIdentity); mail access must have been granted
// (ErrScopeMissing).
func (p *Provider) Exchange(ctx context.Context, code, verifier, nonce, redirect string) (Grant, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, p.client)
	opts := []oauth2.AuthCodeOption{oauth2.VerifierOption(verifier), oauth2.SetAuthURLParam("redirect_uri", redirect)}
	if p.name == Microsoft {
		// The mail resource's token, even when the consent also covered Graph.
		opts = append(opts, oauth2.SetAuthURLParam("scope", p.resourceScope(ResourceMail)))
	}
	tok, err := p.oauth.Exchange(ctx, code, opts...)
	if err != nil {
		return Grant{}, classify(ctx, "exchange", err)
	}
	if err := p.checkScopes(tok); err != nil {
		return Grant{}, err
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return Grant{}, fmt.Errorf("provider: %s: exchange: no ID token: %w", p.name, ErrIdentity)
	}
	claims, err := parseIDToken(raw)
	if err != nil {
		return Grant{}, fmt.Errorf("provider: %s: exchange: %w: %w", p.name, ErrIdentity, err)
	}
	address, err := p.address(claims, nonce)
	if err != nil {
		return Grant{}, fmt.Errorf("provider: %s: exchange: %w: %w", p.name, ErrIdentity, err)
	}
	scopes, _ := tok.Extra("scope").(string)
	if strings.TrimSpace(scopes) == "" {
		scopes = strings.Join(p.oauth.Scopes, " ")
	}
	return Grant{RefreshToken: tok.RefreshToken, AccessToken: tok.AccessToken, Expiry: tok.Expiry, Address: address, Scopes: strings.Join(strings.Fields(scopes), " ")}, nil
}

// checkScopes refuses a token without mail access. A provider that leaves
// the granted scopes out of its answer granted what was asked.
func (p *Provider) checkScopes(tok *oauth2.Token) error {
	granted, _ := tok.Extra("scope").(string)
	if granted == "" {
		return nil
	}
	have := map[string]bool{}
	for _, s := range strings.Fields(granted) {
		have[strings.ToLower(s)] = true
		// Microsoft may name a scope without its resource.
		if i := strings.LastIndex(s, "/"); i >= 0 && i < len(s)-1 {
			have[strings.ToLower(s[i+1:])] = true
		}
	}
	for _, want := range p.mailScopes {
		short := want
		if i := strings.LastIndex(want, "/"); i >= 0 && i < len(want)-1 {
			short = want[i+1:]
		}
		if !have[strings.ToLower(want)] && !have[strings.ToLower(short)] {
			return fmt.Errorf("provider: %s: %w", p.name, ErrScopeMissing)
		}
	}
	return nil
}

// idClaims are the ID token claims Eigenpost reads.
type idClaims struct {
	Email             string          `json:"email"`
	EmailVerified     json.RawMessage `json:"email_verified"`
	PreferredUsername string          `json:"preferred_username"`
	Nonce             string          `json:"nonce"`
	// Audience is aud: one client id, or a list of them.
	Audience json.RawMessage `json:"aud"`
}

// issuedTo reports whether the token's audience names clientID.
func (c idClaims) issuedTo(clientID string) bool {
	var one string
	if json.Unmarshal(c.Audience, &one) == nil {
		return one == clientID
	}
	var many []string
	if json.Unmarshal(c.Audience, &many) == nil {
		for _, a := range many {
			if a == clientID {
				return true
			}
		}
	}
	return false
}

// parseIDToken reads the claims of an ID token taken straight from the
// token endpoint over TLS, which OpenID Connect lets a client trust without
// checking the signature. The mail server proves the address anyway, before
// anything is stored.
func parseIDToken(raw string) (idClaims, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return idClaims{}, errors.New("the ID token is not a JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return idClaims{}, errors.New("the ID token's claims are not base64url")
	}
	var c idClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return idClaims{}, errors.New("the ID token's claims are not JSON")
	}
	return c, nil
}

// address is the signed-in address the claims give, once the nonce matches.
// Google's needs email_verified (true, or "true" as older tokens put it);
// Microsoft's is email, else preferred_username, unverified until the mail
// server accepts it.
func (p *Provider) address(c idClaims, nonce string) (string, error) {
	if nonce == "" || c.Nonce != nonce {
		return "", errors.New("the ID token's nonce is not this sign-in's")
	}
	if !c.issuedTo(p.oauth.ClientID) {
		return "", errors.New("the ID token was not issued to this client")
	}
	candidate := c.Email
	switch p.name {
	case Google:
		v := strings.Trim(string(c.EmailVerified), `"`)
		if v != "true" {
			return "", errors.New("the address is not verified")
		}
	case Microsoft:
		if candidate == "" {
			candidate = c.PreferredUsername
		}
	}
	addr, err := config.NormalizeAddress(candidate)
	if err != nil {
		return "", errors.New("the ID token has no mail address")
	}
	return addr, nil
}

// Token is an access token from a renewal.
type Token struct {
	AccessToken string
	Expiry      time.Time
	// RefreshToken is the new grant when the provider rotated it (Microsoft
	// does on every renewal), else empty: the stored one still holds.
	RefreshToken string
}

// Renew gets a fresh access token for mail from a stored grant. A refused grant is
// ErrInvalidGrant; anything else that goes wrong is ErrUnavailable.
func (p *Provider) Renew(ctx context.Context, refresh string) (Token, error) {
	return p.RenewFor(ctx, refresh, ResourceMail)
}

// RenewFor is Renew for one resource. At Microsoft every renewal names its resource's scopes, since
// one grant can cover two resources and a token never serves both.
func (p *Provider) RenewFor(ctx context.Context, refresh string, resource Resource) (Token, error) {
	ctx = context.WithValue(ctx, oauth2.HTTPClient, p.client)
	var tok *oauth2.Token
	var err error
	if p.name == Microsoft {
		tok, err = p.refreshWithScope(ctx, refresh, p.resourceScope(resource))
	} else {
		tok, err = p.oauth.TokenSource(ctx, &oauth2.Token{RefreshToken: refresh}).Token()
	}
	if err != nil {
		return Token{}, classify(ctx, "renew", err)
	}
	if tok.AccessToken == "" {
		return Token{}, fmt.Errorf("provider: %s: renew: no access token in the answer: %w", p.name, ErrUnavailable)
	}
	out := Token{AccessToken: tok.AccessToken, Expiry: tok.Expiry}
	if tok.RefreshToken != "" && tok.RefreshToken != refresh {
		out.RefreshToken = tok.RefreshToken
	}
	return out, nil
}

// resourceScope is what a Microsoft token request asks for to get resource's token.
func (p *Provider) resourceScope(resource Resource) string {
	switch resource {
	case ResourceGraph:
		return "offline_access " + GraphMailboxSettingsScope
	case ResourceGraphMail:
		return "offline_access " + GraphMailboxSettingsScope + " " + GraphMailReadBasicScope
	}
	return strings.Join(p.oauth.Scopes, " ")
}

// refreshWithScope is a refresh-token request that names its scope, which x/oauth2's own refresh
// can't send. A refusal comes back as *oauth2.RetrieveError, for classify; its body is never kept.
func (p *Provider) refreshWithScope(ctx context.Context, refresh, scope string) (*oauth2.Token, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {p.oauth.ClientID},
		"client_secret": {p.oauth.ClientSecret},
		"scope":         {scope},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.oauth.Endpoint.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Error        string `json:"error"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body)
	if resp.StatusCode != http.StatusOK {
		return nil, &oauth2.RetrieveError{Response: resp, ErrorCode: body.Error}
	}
	if decodeErr != nil {
		return nil, fmt.Errorf("the answer is not JSON: %w", decodeErr)
	}
	tok := &oauth2.Token{AccessToken: body.AccessToken, RefreshToken: body.RefreshToken}
	if body.ExpiresIn > 0 {
		tok.Expiry = time.Now().Add(time.Duration(body.ExpiresIn) * time.Second)
	}
	return tok, nil
}

// classify turns a token request's failure into ErrInvalidGrant,
// ErrUnavailable or the caller's cancellation. The message keeps only the
// status and error code: x/oauth2's own includes the answer's body.
func classify(ctx context.Context, step string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("provider: %s: %w", step, ctxErr)
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		status := 0
		if re.Response != nil {
			status = re.Response.StatusCode
		}
		if re.ErrorCode == "invalid_grant" {
			return fmt.Errorf("provider: %s: refused (%d invalid_grant): %w", step, status, ErrInvalidGrant)
		}
		return fmt.Errorf("provider: %s: refused (%d %s): %w", step, status, safeCode(re.ErrorCode), ErrUnavailable)
	}
	return fmt.Errorf("provider: %s: %w: %w", step, ErrUnavailable, err)
}

// safeCode keeps an OAuth error code, which RFC 6749 limits to a few
// printable characters, and drops anything else.
func safeCode(code string) string {
	if code == "" || len(code) > 64 {
		return "error"
	}
	for _, r := range code {
		if r < 0x20 || r > 0x7e || r == ' ' {
			return "error"
		}
	}
	return code
}
