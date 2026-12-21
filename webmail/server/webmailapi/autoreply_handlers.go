package webmailapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/config"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/sieve"
	"github.com/eigenpost/eigenpost/webmail/server/mailfeatures"
)

// AutoReplyManager is what the auto-reply routes need from ManageSieve: the
// script operations and the server's Sieve extensions. *sieve.Pool and
// *sieve.Client implement it.
type AutoReplyManager = mailfeatures.SieveManager

// ProviderTokens hands out a provider account's access token for a resource;
// *provider.Tokens implements it.
type ProviderTokens interface {
	TokenFor(ctx context.Context, provider, userID, accountID string, resource provider.Resource) (string, error)
}

// UserReader reads the stored User; auth.Service implements it. The
// auto-reply's :from is the primary account's sign-in address, which the
// access token doesn't carry.
type UserReader interface {
	GetUser(ctx context.Context, userID string) (auth.User, error)
}

// WithProviderAutoReply serves Google and Microsoft accounts' auto-reply
// through Gmail's and Microsoft Graph's APIs, with tokens. Without it they
// read as having none.
func WithProviderAutoReply(tokens ProviderTokens) AutoReplyOption {
	return func(h *autoReplyHandlers) { h.tokens = tokens }
}

// WithProviderAPIs points the Gmail and Graph calls elsewhere, for tests.
func WithProviderAPIs(gmail, graph string, client *http.Client) AutoReplyOption {
	return func(h *autoReplyHandlers) { h.gmailURL, h.graphURL, h.client = gmail, graph, client }
}

// AutoReplyOption configures NewAutoReplyHandlers.
type AutoReplyOption func(*autoReplyHandlers)

// WithAutoReplyClock sets the clock `ended` and `scheduled` are read
// against (time.Now by default).
func WithAutoReplyClock(now func() time.Time) AutoReplyOption {
	return func(h *autoReplyHandlers) { h.now = now }
}

type autoReplyHandlers struct {
	manager AutoReplyManager
	resolve SieveConfigResolver
	users   UserReader
	now     func() time.Time

	tokens             ProviderTokens
	gmailURL, graphURL string
	client             *http.Client
}

// NewAutoReplyHandlers serves GET and PUT
// /api/v1/accounts/{accountID}/auto-reply. The auto-reply is a block Eigenpost
// owns in the account's active Sieve script, so the rest of the script is
// left as the user or another client wrote it; on a Google or Microsoft
// account, the provider's own auto-reply (WithProviderAutoReply).
func NewAutoReplyHandlers(manager AutoReplyManager, resolve SieveConfigResolver, users UserReader, opts ...AutoReplyOption) http.Handler {
	h := &autoReplyHandlers{manager: manager, resolve: resolve, users: users, now: time.Now,
		gmailURL: mailfeatures.GmailBaseURL, graphURL: mailfeatures.GraphBaseURL}
	for _, o := range opts {
		o(h)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/auto-reply", h.get)
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/auto-reply", h.put)
	return mux
}

// The auto-reply's limits.
const (
	autoReplyMaxSubject  = 200
	autoReplyMaxBody     = 4000
	autoReplyMinDays     = 1
	autoReplyMaxDays     = 30
	autoReplyDefaultDays = 7
)

// autoReplyResponse is the GET shape when the account can have an
// auto-reply; otherwise the body is only {"available": false}.
type autoReplyResponse struct {
	Available bool   `json:"available"`
	Dates     bool   `json:"dates"`
	On        bool   `json:"on"`
	Ended     bool   `json:"ended"`
	Scheduled bool   `json:"scheduled"`
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	Start     string `json:"start,omitempty"`
	End       string `json:"end,omitempty"`
	Days      int    `json:"days"`
	// Unavailable names the fields the account's provider doesn't keep, each
	// with who decides it ("google", "microsoft"); omitted when there are none.
	Unavailable map[string]string `json:"unavailable,omitempty"`
}

var unavailableAutoReply = map[string]any{"available": false}

// errNoAutoReply means the account has nowhere to keep an auto-reply: no
// Sieve server, or a provider account the auto-reply isn't served for.
var errNoAutoReply = errors.New("api: auto-reply: the account has none")

// autoReply is the account's auto-reply, chosen by how it signs in. A
// provider account whose grant lacks the scope is provider.ErrAccessNeeded,
// before the provider is asked.
func (h *autoReplyHandlers) autoReply(r *http.Request, user auth.User) (mailfeatures.AutoReply, error) {
	account, _ := api.AccountFromContext(r.Context())
	if account.IsProvider() {
		if h.tokens == nil {
			return nil, errNoAutoReply
		}
		if !provider.HasScope(account.ProviderScopes, provider.FeatureScope(account.SignInKind, provider.FeatureAutoReply)) {
			return nil, provider.ErrAccessNeeded
		}
		token := func(resource provider.Resource) mailfeatures.TokenSource {
			return func(ctx context.Context) (string, error) {
				return h.tokens.TokenFor(ctx, account.SignInKind, user.ID, account.ID, resource)
			}
		}
		if account.SignInKind == auth.SignInMicrosoft {
			return mailfeatures.NewGraphAutoReply(h.graphURL, token(provider.ResourceGraph), h.client), nil
		}
		return mailfeatures.NewGmailAutoReply(h.gmailURL, token(provider.ResourceMail), h.client), nil
	}
	cfg, err := h.resolve(r.Context(), r.PathValue("accountID"))
	if errors.Is(err, config.ErrSieveNotConfigured) {
		return nil, errNoAutoReply
	}
	if err != nil {
		return nil, err
	}
	return mailfeatures.SieveAutoReply{Manager: h.manager, Config: cfg, From: func(ctx context.Context) (string, error) {
		return h.address(ctx, user)
	}}, nil
}

func (h *autoReplyHandlers) get(w http.ResponseWriter, r *http.Request) {
	user, _ := api.UserFromContext(r.Context())
	ar, err := h.autoReply(r, user)
	if errors.Is(err, errNoAutoReply) {
		api.WriteJSON(w, http.StatusOK, unavailableAutoReply)
		return
	}
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	state, err := ar.Get(r.Context())
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	if !state.Available {
		api.WriteJSON(w, http.StatusOK, unavailableAutoReply)
		return
	}
	api.WriteJSON(w, http.StatusOK, h.response(state))
}

// response is the GET shape of state, with ended and scheduled read on the
// handlers' clock.
func (h *autoReplyHandlers) response(state mailfeatures.AutoReplyState) autoReplyResponse {
	a := state.AutoReply
	today := h.now().UTC().Format(time.DateOnly)
	return autoReplyResponse{
		Available: true, Dates: state.Dates, Unavailable: state.Unavailable,
		On: a.On, Subject: a.Subject, Body: a.Body, Start: a.Start, End: a.End, Days: a.Days,
		Ended:     a.On && a.End != "" && a.End < today,
		Scheduled: a.On && a.Start != "" && a.Start > today,
	}
}

type autoReplyRequest struct {
	On      bool    `json:"on"`
	Subject string  `json:"subject"`
	Body    string  `json:"body"`
	Start   *string `json:"start"`
	End     *string `json:"end"`
	Days    int     `json:"days"`
}

var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// validDate reports whether s is a real YYYY-MM-DD date.
func validDate(s string) bool {
	if !datePattern.MatchString(s) {
		return false
	}
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// validate checks the body against docs/api/filters-and-auto-reply.md#save-the-auto-reply and returns
// the auto-reply it asks for, or the 400's message. Fields the backend doesn't
// keep (unavailable) aren't checked: the subject is dropped, days is the default.
func (req autoReplyRequest) validate(unavailable map[string]string) (sieve.AutoReply, string) {
	a := sieve.AutoReply{On: req.On, Subject: req.Subject, Body: req.Body, Days: req.Days}
	if _, off := unavailable["subject"]; off {
		a.Subject = ""
	}
	if _, off := unavailable["days"]; off {
		a.Days = autoReplyDefaultDays
	}
	if req.Start != nil {
		a.Start = *req.Start
	}
	if req.End != nil {
		a.End = *req.End
	}
	switch {
	case a.Subject == "" && unavailable["subject"] == "":
		return a, "subject is required"
	case strings.ContainsAny(a.Subject, "\r\n"):
		return a, "subject must be one line"
	case utf8.RuneCountInString(a.Subject) > autoReplyMaxSubject:
		return a, "subject is over 200 characters"
	case a.Body == "":
		return a, "body is required"
	case utf8.RuneCountInString(a.Body) > autoReplyMaxBody:
		return a, "body is over 4,000 characters"
	case a.Days < autoReplyMinDays || a.Days > autoReplyMaxDays:
		return a, "days must be between 1 and 30"
	case a.Start != "" && !validDate(a.Start):
		return a, "start must be a date (YYYY-MM-DD)"
	case a.End != "" && !validDate(a.End):
		return a, "end must be a date (YYYY-MM-DD)"
	case a.Start != "" && a.End != "" && a.Start > a.End:
		return a, "start is after end"
	}
	return a, ""
}

func writeInvalidAutoReply(w http.ResponseWriter, msg string) {
	api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": msg})
}

func (h *autoReplyHandlers) put(w http.ResponseWriter, r *http.Request) {
	user, ok := api.UserFromContext(r.Context())
	if !ok {
		api.WriteJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthenticated"})
		return
	}
	var req autoReplyRequest
	if !api.DecodeJSON(w, r, &req, api.InvalidRequestBody) {
		return
	}
	account, _ := api.AccountFromContext(r.Context())
	unavailable := map[string]string(nil)
	switch account.SignInKind {
	case auth.SignInGoogle:
		unavailable = mailfeatures.GmailUnavailable
	case auth.SignInMicrosoft:
		unavailable = mailfeatures.GraphUnavailable
	}
	a, msg := req.validate(unavailable)
	if msg != "" {
		writeInvalidAutoReply(w, msg)
		return
	}

	ar, err := h.autoReply(r, user)
	if errors.Is(err, errNoAutoReply) {
		api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "sieve_not_configured", "message": "No filter server for this account"})
		return
	}
	if err != nil {
		writeAutoReplyError(w, r, err)
		return
	}
	state, err := ar.Put(r.Context(), a)
	switch {
	case errors.Is(err, mailfeatures.ErrUnsupported):
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "unsupported_extension",
			"message": api.MsgMailUnsupported,
		})
	case errors.Is(err, mailfeatures.ErrNoDates):
		writeInvalidAutoReply(w, "the mail server does not support dates")
	case errors.Is(err, mailfeatures.ErrBothDates):
		writeInvalidAutoReply(w, "set both the first and the last day, or neither")
	case err != nil:
		writeAutoReplyError(w, r, err)
	default:
		api.WriteJSON(w, http.StatusOK, h.response(state))
	}
}

// address is the account's address for :from and :addresses: its address
// (the sign-in address for the primary account), else the IMAP username
// when it is an address, else "" (left out).
func (h *autoReplyHandlers) address(ctx context.Context, user auth.User) (string, error) {
	account, ok := api.AccountFromContext(ctx)
	if !ok {
		return "", errors.New("api: auto-reply: no account in request context")
	}
	if account.IsPrimary && user.SignInAddress == nil {
		stored, err := h.users.GetUser(ctx, user.ID)
		if err != nil {
			return "", err
		}
		user.SignInAddress = stored.SignInAddress
	}
	return api.AccountAddress(user, auth.AccountSummary{ID: account.ID, IMAPUsername: account.IMAPUsername, IsPrimary: account.IsPrimary}), nil
}

// writeAutoReplyError maps a ManageSieve or provider failure to the shared
// error bodies with fixed messages: no server name or server text reaches the client
// (docs/api/errors.md#messages-that-never-name-a-mail-server); the detail is logged.
func writeAutoReplyError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *sieve.ErrReauthRequired
	var rejected *sieve.ScriptRejected
	switch {
	case writeProviderError(w, r, "auto-reply", err):
	case errors.As(err, &reauth):
		slog.Default().InfoContext(r.Context(), "api: auto-reply: sieve login failed", "accountID", r.PathValue("accountID"), "error", err)
		api.WriteJSON(w, http.StatusConflict, map[string]any{"error": "reauth_required", "message": "Sign-in to the mail server failed"})
	case errors.As(err, &rejected):
		slog.Default().InfoContext(r.Context(), "api: auto-reply: script rejected", "accountID", r.PathValue("accountID"), "error", err)
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "script_rejected", "message": "The mail server rejected the auto-reply"})
	case api.IsUnavailable(err):
		slog.Default().WarnContext(r.Context(), "api: auto-reply: sieve server unavailable", "accountID", r.PathValue("accountID"), "error", err)
		api.WriteJSON(w, http.StatusBadGateway, api.MailErrorBody(r, "imap_unavailable", api.MailServerUnavailableMessage))
	default:
		api.WriteInternalError(w, r, err)
	}
}

// writeProviderError writes the answer to a provider API's failure for feature ("auto-reply",
// "filters") and reports whether err was one: access not allowed, a refused grant, or a provider
// that failed.
func writeProviderError(w http.ResponseWriter, r *http.Request, feature string, err error) bool {
	log := slog.Default().With("feature", feature, "accountID", r.PathValue("accountID"), "error", err)
	switch {
	case errors.Is(err, provider.ErrAccessNeeded):
		log.InfoContext(r.Context(), "api: no access at the provider")
		api.WriteJSON(w, http.StatusForbidden, map[string]any{"error": "provider_access_needed", "message": "Access was not allowed"})
	case errors.Is(err, provider.ErrInvalidGrant):
		log.InfoContext(r.Context(), "api: the provider refused the grant")
		api.WriteJSON(w, http.StatusConflict, map[string]any{"error": "reauth_required", "message": api.MsgMailSignIn})
	case errors.Is(err, provider.ErrUnavailable):
		log.WarnContext(r.Context(), "api: the provider is unavailable")
		api.WriteJSON(w, http.StatusBadGateway, api.MailErrorBody(r, "imap_unavailable", api.MailServerUnavailableMessage))
	default:
		return false
	}
	return true
}
