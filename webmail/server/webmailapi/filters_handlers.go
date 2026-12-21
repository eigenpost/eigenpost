package webmailapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/provider"
	"github.com/eigenpost/eigenpost/core/server/sieve"
	"github.com/eigenpost/eigenpost/webmail/server/mailfeatures"
)

// FiltersManager is what the filters routes need from ManageSieve: the
// script operations and the server's Sieve extensions. *sieve.Pool and
// *sieve.Client implement it.
type FiltersManager = AutoReplyManager

type filtersHandlers struct {
	manager FiltersManager
	resolve SieveConfigResolver
	imap    ImapResolver

	tokens             ProviderTokens
	gmailURL, graphURL string
	client             *http.Client
}

// FiltersOption configures NewFiltersHandlers.
type FiltersOption func(*filtersHandlers)

// WithProviderFilters serves Google and Microsoft accounts' filters through
// Gmail's and Microsoft Graph's APIs, with tokens. Without it they read as
// having no filter server.
func WithProviderFilters(tokens ProviderTokens) FiltersOption {
	return func(h *filtersHandlers) { h.tokens = tokens }
}

// WithFiltersProviderAPIs points the Gmail and Graph calls elsewhere, for tests.
func WithFiltersProviderAPIs(gmail, graph string, client *http.Client) FiltersOption {
	return func(h *filtersHandlers) { h.gmailURL, h.graphURL, h.client = gmail, graph, client }
}

// NewFiltersHandlers serves the filter rules: GET and PUT
// /api/v1/accounts/{accountID}/filters and POST .../filters/activate. The
// rules are a block Eigenpost owns in its own script (sieve.ScriptName);
// resolveIMAP finds the Trash folder a delete files into. On a Google or
// Microsoft account they are the provider's own filters (WithProviderFilters).
func NewFiltersHandlers(manager FiltersManager, resolve SieveConfigResolver, resolveIMAP ImapResolver, opts ...FiltersOption) http.Handler {
	h := &filtersHandlers{manager: manager, resolve: resolve, imap: resolveIMAP,
		gmailURL: mailfeatures.GmailBaseURL, graphURL: mailfeatures.GraphBaseURL}
	for _, o := range opts {
		o(h)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/filters", h.get)
	mux.HandleFunc("PUT /api/v1/accounts/{accountID}/filters", h.put)
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/filters/activate", h.activate)
	return mux
}

type filterExtensions struct {
	Mailbox    bool `json:"mailbox"`
	IMAP4Flags bool `json:"imap4flags"`
	Copy       bool `json:"copy"`
}

type filtersResponse struct {
	Rules       []sieve.Rule     `json:"rules"`
	Extensions  filterExtensions `json:"extensions"`
	Active      bool             `json:"active"`
	OtherActive *string          `json:"otherActive"`
	// Unavailable names what the account's provider can't do, each with who
	// decides it ("google", "microsoft"); omitted on a Sieve server.
	Unavailable map[string]string `json:"unavailable,omitempty"`
	// Foreign are the provider's rules the editor can't express: read-only,
	// deletable. Omitted on a Sieve server and when there are none.
	Foreign []mailfeatures.ForeignRule `json:"foreign,omitempty"`
}

type filtersRequest struct {
	Rules []sieve.Rule `json:"rules"`
	// Foreign are the ids of the provider's foreign rules to keep; the rest are
	// deleted. Absent keeps every one.
	Foreign []string `json:"foreign"`
}

// providerRules is a Google or Microsoft account's filters at its provider; nil
// for any other account, or when provider filters aren't served. A grant
// without the scope is provider.ErrAccessNeeded, before the provider is asked.
func (h *filtersHandlers) providerRules(r *http.Request) (mailfeatures.Rules, error) {
	account, _ := api.AccountFromContext(r.Context())
	if !account.IsProvider() || h.tokens == nil {
		return nil, nil
	}
	if !provider.HasScope(account.ProviderScopes, provider.FeatureScope(account.SignInKind, provider.FeatureFilters)) {
		return nil, provider.ErrAccessNeeded
	}
	user, _ := api.UserFromContext(r.Context())
	token := func(ctx context.Context) (string, error) {
		return h.tokens.TokenFor(ctx, account.SignInKind, user.ID, account.ID, provider.FeatureResource(account.SignInKind, provider.FeatureFilters))
	}
	if account.SignInKind == auth.SignInMicrosoft {
		return mailfeatures.NewGraphRules(h.graphURL, token, h.client), nil
	}
	return mailfeatures.NewGmailRules(h.gmailURL, token, h.client), nil
}

// providerFiltersBody is the GET shape of a provider's rules: always running,
// since a provider has no scripts to choose between.
func providerFiltersBody(set mailfeatures.RuleSet, unavailable map[string]string) filtersResponse {
	if set.Rules == nil {
		set.Rules = []sieve.Rule{}
	}
	return filtersResponse{Rules: set.Rules, Extensions: filterExtensions{IMAP4Flags: true, Copy: true}, Active: true,
		Unavailable: unavailable, Foreign: set.Foreign}
}

// writeProviderRulesError maps a provider's failure on the filters.
func writeProviderRulesError(w http.ResponseWriter, r *http.Request, err error) {
	var unavailable *mailfeatures.UnavailableError
	switch {
	case errors.As(err, &unavailable):
		owner := map[string]string{"google": "Gmail", "microsoft": "Outlook"}[unavailable.Owner]
		api.WriteJSON(w, http.StatusConflict, map[string]any{
			"error":   "filter_action_unavailable",
			"message": "Not available on " + owner + ": " + unavailable.What,
		})
	case errors.Is(err, mailfeatures.ErrRejected):
		slog.Default().InfoContext(r.Context(), "api: filters: the provider refused a rule", "accountID", r.PathValue("accountID"), "error", err)
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "script_rejected", "message": "The mail server rejected the filters"})
	case writeProviderError(w, r, "filters", err):
	default:
		api.WriteInternalError(w, r, err)
	}
}

// filtersState is the account's scripts as the routes need them.
type filtersState struct {
	active  string // the active script's name, or ""
	exists  bool   // Eigenpost's script exists
	content string // Eigenpost's script, when it exists
}

func (h *filtersHandlers) get(w http.ResponseWriter, r *http.Request) {
	if rules, err := h.providerRules(r); rules != nil || err != nil {
		set := mailfeatures.RuleSet{}
		if err == nil {
			set, err = rules.List(r.Context())
		}
		if err != nil {
			writeProviderRulesError(w, r, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, providerFiltersBody(set, rules.Capabilities()))
		return
	}
	cfg, ext, ok := h.begin(w, r)
	if !ok {
		return
	}
	st, err := h.state(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	// Rules that can't be read (no block yet, or a header broken by hand)
	// show as none; the next save writes a fresh block.
	rules, _ := sieve.ReadRules(st.content)
	api.WriteJSON(w, http.StatusOK, filtersBody(rules, ext, st.active))
}

func (h *filtersHandlers) put(w http.ResponseWriter, r *http.Request) {
	var req filtersRequest
	if !decodeFiltersBody(w, r, &req) {
		return
	}
	if req.Rules == nil {
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": "rules is required"})
		return
	}
	if err := sieve.ValidateRules(req.Rules); err != nil {
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "message": err.Error()})
		return
	}
	if rules, err := h.providerRules(r); rules != nil || err != nil {
		set := mailfeatures.RuleSet{}
		if err == nil {
			set, err = rules.Replace(r.Context(), req.Rules, req.Foreign)
		}
		if err != nil {
			writeProviderRulesError(w, r, err)
			return
		}
		api.WriteJSON(w, http.StatusOK, providerFiltersBody(set, rules.Capabilities()))
		return
	}

	cfg, ext, ok := h.begin(w, r)
	if !ok {
		return
	}
	if err := sieve.CheckActions(req.Rules, ext); err != nil {
		var unavailable *sieve.ActionUnavailableError
		if errors.As(err, &unavailable) {
			writeActionUnavailable(w, unavailable.Action)
		} else {
			api.WriteInternalError(w, r, err)
		}
		return
	}

	trash := ""
	if sieve.HasDelete(req.Rules) {
		var ok bool
		if trash, ok = h.trash(w, r); !ok {
			return
		}
	}
	block, err := sieve.RulesBlock(req.Rules, ext, trash)
	if err != nil {
		api.WriteInternalError(w, r, err)
		return
	}

	st, err := h.state(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	script := sieve.InsertRules(st.content, block, sieve.RulesRequire(req.Rules, ext))
	if err := h.manager.PutScript(r.Context(), cfg, sieve.ScriptName, script); err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	// Like the auto-reply, the rules take over only an account with no
	// active script; another active script stays so, and the reply says so.
	if st.active == "" {
		if err := h.manager.SetActive(r.Context(), cfg, sieve.ScriptName); err != nil {
			writeSieveError(w, r, err, false)
			return
		}
		st.active = sieve.ScriptName
	}
	api.WriteJSON(w, http.StatusOK, filtersBody(req.Rules, ext, st.active))
}

func (h *filtersHandlers) activate(w http.ResponseWriter, r *http.Request) {
	cfg, ext, ok := h.begin(w, r)
	if !ok {
		return
	}
	st, err := h.state(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return
	}
	if !st.exists {
		// No rules saved yet: an empty rules block, so there is a script to
		// make active and it reads as no rules.
		block, err := sieve.RulesBlock(nil, ext, "")
		if err != nil {
			api.WriteInternalError(w, r, err)
			return
		}
		st.content = sieve.InsertRules("", block, nil)
		if err := h.manager.PutScript(r.Context(), cfg, sieve.ScriptName, st.content); err != nil {
			writeSieveError(w, r, err, false)
			return
		}
	}
	if st.active != sieve.ScriptName {
		// The auto-reply runs from the active script, so it comes along.
		if err := activateWithAutoReply(r.Context(), h.manager, cfg, sieve.ScriptName); err != nil {
			writeSieveError(w, r, err, false)
			return
		}
	}
	rules, _ := sieve.ReadRules(st.content)
	api.WriteJSON(w, http.StatusOK, filtersBody(rules, ext, sieve.ScriptName))
}

// begin resolves the account's Sieve settings and reads the server's
// extensions, writing the error response itself when either fails.
func (h *filtersHandlers) begin(w http.ResponseWriter, r *http.Request) (sieve.SieveConfig, sieve.Extensions, bool) {
	cfg, err := resolveSieveConfig(w, r, h.resolve)
	if err != nil {
		return sieve.SieveConfig{}, nil, false
	}
	ext, err := h.manager.Extensions(r.Context(), cfg)
	if err != nil {
		writeSieveError(w, r, err, false)
		return sieve.SieveConfig{}, nil, false
	}
	return cfg, ext, true
}

// state reads which script is active and Eigenpost's script.
func (h *filtersHandlers) state(ctx context.Context, cfg sieve.SieveConfig) (filtersState, error) {
	scripts, err := h.manager.ListScripts(ctx, cfg)
	if err != nil {
		return filtersState{}, err
	}
	var st filtersState
	for _, s := range scripts {
		if s.Active {
			st.active = s.Name
		}
		if s.Name == sieve.ScriptName {
			st.exists = true
		}
	}
	if !st.exists {
		return st, nil
	}
	script, err := h.manager.GetScript(ctx, cfg, sieve.ScriptName)
	if err != nil {
		return filtersState{}, err
	}
	st.content = script.Content
	return st, nil
}

// trash resolves the account's Trash folder through the IMAP folder roles.
// An account without one can't delete by filter: 409, like any action the
// server can't do.
func (h *filtersHandlers) trash(w http.ResponseWriter, r *http.Request) (string, bool) {
	engine, err := h.imap(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeImapError(w, r, err)
		return "", false
	}
	defer closeEngine(r.Context(), engine)
	name, err := engine.ResolveSpecialFolder(r.Context(), imap.SpecialFolderTrash)
	var unsupported *imap.ErrUnsupported
	switch {
	case errors.As(err, &unsupported):
		writeActionUnavailable(w, sieve.ActionDelete)
		return "", false
	case err != nil:
		writeImapError(w, r, err)
		return "", false
	}
	return name, true
}

func filtersBody(rules []sieve.Rule, ext sieve.Extensions, active string) filtersResponse {
	if rules == nil {
		rules = []sieve.Rule{}
	}
	resp := filtersResponse{
		Rules: rules,
		Extensions: filterExtensions{
			Mailbox:    ext.Has("mailbox"),
			IMAP4Flags: ext.Has("imap4flags"),
			Copy:       ext.Has("copy"),
		},
		Active: active == sieve.ScriptName,
	}
	if active != "" && active != sieve.ScriptName {
		resp.OtherActive = &active
	}
	return resp
}

func writeActionUnavailable(w http.ResponseWriter, action string) {
	api.WriteJSON(w, http.StatusConflict, map[string]any{
		"error":   "filter_action_unavailable",
		"message": "Not offered by this mail server: " + action,
	})
}

// decodeFiltersBody decodes a PUT body. It may be as large as a script:
// 200 rules with long values are well over the usual JSON limit.
func decodeFiltersBody(w http.ResponseWriter, r *http.Request, dst *filtersRequest) bool {
	return api.DecodeJSONBody(w, r, dst, api.InvalidRequestBody, maxSieveScriptBytes, false, false)
}
