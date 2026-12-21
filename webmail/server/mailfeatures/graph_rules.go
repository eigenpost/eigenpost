package mailfeatures

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/sieve"
)

const graphRules = "/v1.0/me/mailFolders/inbox/messageRules"

// GraphRules is a Microsoft account's filters: the inbox rules in Microsoft Graph
// (MailboxSettings.ReadWrite, and Mail.ReadBasic for the folders they move into).
type GraphRules struct {
	api apiClient
}

// NewGraphRules calls base (GraphBaseURL outside tests) with the account's Graph token; a nil
// client gets a default one.
func NewGraphRules(base string, token TokenSource, client *http.Client) GraphRules {
	return GraphRules{api: newAPIClient(base, token, client)}
}

// GraphRulesUnavailable is what Outlook's inbox rules can't do: flag, match a subject or list
// exactly, or join several conditions by "or".
var GraphRulesUnavailable = map[string]string{
	sieve.ActionFlag: "microsoft", "subject.is": "microsoft", "list.is": "microsoft", "any": "microsoft",
}

// Capabilities is GraphRulesUnavailable.
func (GraphRules) Capabilities() map[string]string { return GraphRulesUnavailable }

type graphRecipient struct {
	EmailAddress struct {
		Address string `json:"address"`
	} `json:"emailAddress"`
}

type graphPredicates struct {
	SenderContains    []string         `json:"senderContains,omitempty"`
	RecipientContains []string         `json:"recipientContains,omitempty"`
	SubjectContains   []string         `json:"subjectContains,omitempty"`
	HeaderContains    []string         `json:"headerContains,omitempty"`
	FromAddresses     []graphRecipient `json:"fromAddresses,omitempty"`
	SentToAddresses   []graphRecipient `json:"sentToAddresses,omitempty"`
}

type graphActions struct {
	MoveToFolder        string           `json:"moveToFolder,omitempty"`
	MarkAsRead          bool             `json:"markAsRead,omitempty"`
	Delete              bool             `json:"delete,omitempty"`
	ForwardTo           []graphRecipient `json:"forwardTo,omitempty"`
	StopProcessingRules bool             `json:"stopProcessingRules,omitempty"`
}

// graphRule is a rule as written; graphRuleRead as read, with every predicate and action kept
// so one Eigenpost doesn't know makes the rule foreign.
type graphRule struct {
	DisplayName string           `json:"displayName"`
	Sequence    int              `json:"sequence"`
	IsEnabled   bool             `json:"isEnabled"`
	Conditions  *graphPredicates `json:"conditions,omitempty"`
	Exceptions  *graphPredicates `json:"exceptions,omitempty"`
	Actions     graphActions     `json:"actions"`
}

type graphRuleRead struct {
	ID          string                     `json:"id"`
	DisplayName string                     `json:"displayName"`
	Sequence    int                        `json:"sequence"`
	IsEnabled   bool                       `json:"isEnabled"`
	Conditions  map[string]json.RawMessage `json:"conditions"`
	Exceptions  map[string]json.RawMessage `json:"exceptions"`
	Actions     map[string]json.RawMessage `json:"actions"`
}

// List reads every inbox rule, in Outlook's order.
func (g GraphRules) List(ctx context.Context) (RuleSet, error) {
	read, folders, err := g.read(ctx, false)
	if err != nil {
		return RuleSet{}, err
	}
	set := RuleSet{Rules: []sieve.Rule{}, Foreign: []ForeignRule{}}
	for _, raw := range read {
		if r, ok := graphRuleOf(raw, folders); ok {
			set.Rules = append(set.Rules, r)
		} else {
			set.Foreign = append(set.Foreign, ForeignRule{ID: raw.ID, Description: raw.DisplayName})
		}
	}
	return set, nil
}

// Replace keeps a rule whose conditions and actions are unchanged, updating only its name,
// order and whether it is on; a changed one is made again, and the old one deleted after.
func (g GraphRules) Replace(ctx context.Context, rules []sieve.Rule, keep []string) (RuleSet, error) {
	moves := slices.ContainsFunc(rules, func(r sieve.Rule) bool {
		return slices.ContainsFunc(r.Actions, func(a sieve.Action) bool { return a.Type == sieve.ActionMove })
	})
	read, folders, err := g.read(ctx, moves)
	if err != nil {
		return RuleSet{}, err
	}
	built := make([]graphRule, len(rules))
	for i, r := range rules {
		if built[i], err = graphRuleFor(r, i+1, folders); err != nil {
			return RuleSet{}, err
		}
	}
	existing := map[string]graphRuleRead{}
	var foreign []ForeignRule
	for _, raw := range read {
		if _, ok := graphRuleOf(raw, folders); ok {
			existing[raw.ID] = raw
		} else {
			foreign = append(foreign, ForeignRule{ID: raw.ID})
		}
	}
	stays := kept{}
	stays.keepForeign(foreign, keep)
	patches := map[string]map[string]any{}
	for i, r := range rules {
		raw, ok := existing[r.ID]
		if !ok || stays[r.ID] {
			continue
		}
		old, _ := graphRuleOf(raw, folders)
		before, err := graphRuleFor(old, raw.Sequence, folders)
		if err != nil || !reflect.DeepEqual(before.Conditions, built[i].Conditions) ||
			!reflect.DeepEqual(before.Exceptions, built[i].Exceptions) || !reflect.DeepEqual(before.Actions, built[i].Actions) {
			continue
		}
		stays[r.ID] = true
		if raw.DisplayName != built[i].DisplayName || raw.Sequence != built[i].Sequence || raw.IsEnabled != built[i].IsEnabled {
			patches[r.ID] = map[string]any{"displayName": built[i].DisplayName, "sequence": built[i].Sequence, "isEnabled": built[i].IsEnabled}
		}
	}
	// New rules first, old ones after: a failure partway leaves a duplicate, never a lost rule.
	for i, r := range rules {
		if patch, ok := patches[r.ID]; ok {
			if err := g.api.do(ctx, http.MethodPatch, graphRules+"/"+url.PathEscape(r.ID), patch, nil); err != nil {
				return RuleSet{}, err
			}
			continue
		}
		if _, ok := existing[r.ID]; ok && stays[r.ID] {
			continue
		}
		if err := g.api.do(ctx, http.MethodPost, graphRules, built[i], nil); err != nil {
			return RuleSet{}, err
		}
	}
	for _, raw := range read {
		if !stays[raw.ID] {
			if err := g.api.do(ctx, http.MethodDelete, graphRules+"/"+url.PathEscape(raw.ID), nil, nil); err != nil {
				return RuleSet{}, err
			}
		}
	}
	return g.List(ctx)
}

// read is the inbox rules in order and, when one moves mail or moves is set, the folders by path.
func (g GraphRules) read(ctx context.Context, moves bool) ([]graphRuleRead, map[string]string, error) {
	var rules struct {
		Value []graphRuleRead `json:"value"`
	}
	if err := g.api.do(ctx, http.MethodGet, graphRules, nil, &rules); err != nil {
		return nil, nil, err
	}
	sort.SliceStable(rules.Value, func(i, j int) bool { return rules.Value[i].Sequence < rules.Value[j].Sequence })
	for _, r := range rules.Value {
		var target string
		moves = moves || (json.Unmarshal(r.Actions["moveToFolder"], &target) == nil && target != "")
	}
	if !moves {
		return rules.Value, map[string]string{}, nil
	}
	folders, err := g.folders(ctx)
	if err != nil {
		return nil, nil, err
	}
	return rules.Value, folders, nil
}

// graphFolderDepth bounds the walk down the folder tree.
const graphFolderDepth = 6

// folders is every mail folder's id by its path as IMAP names it ("Inbox/Receipts").
// shortcut: one page of up to 250 folders per level, no @odata.nextLink; follow it if a mailbox has more.
func (g GraphRules) folders(ctx context.Context) (map[string]string, error) {
	type folder struct {
		ID               string `json:"id"`
		DisplayName      string `json:"displayName"`
		ChildFolderCount int    `json:"childFolderCount"`
	}
	paths := map[string]string{}
	var walk func(path, prefix string, depth int) error
	walk = func(path, prefix string, depth int) error {
		var page struct {
			Value []folder `json:"value"`
		}
		if err := g.api.do(ctx, http.MethodGet, path+"?$top=250", nil, &page); err != nil {
			return err
		}
		for _, f := range page.Value {
			name := prefix + f.DisplayName
			paths[name] = f.ID
			if f.ChildFolderCount > 0 && depth < graphFolderDepth {
				if err := walk("/v1.0/me/mailFolders/"+url.PathEscape(f.ID)+"/childFolders", name+"/", depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return paths, walk("/v1.0/me/mailFolders", "", 1)
}

// folderID is the id of the folder named name, matched without regard to case ("INBOX" is "Inbox").
func folderID(folders map[string]string, name string) string {
	for path, id := range folders {
		if strings.EqualFold(path, name) {
			return id
		}
	}
	return ""
}

func recipients(address string) []graphRecipient {
	var r graphRecipient
	r.EmailAddress.Address = address
	return []graphRecipient{r}
}

// graphRuleFor is the inbox rule for r at sequence, or an *UnavailableError.
func graphRuleFor(r sieve.Rule, sequence int, folders map[string]string) (graphRule, error) {
	no := func(what string) (graphRule, error) {
		return graphRule{}, &UnavailableError{What: what, Owner: "microsoft"}
	}
	if r.Match == sieve.MatchAny && len(r.Conditions) > 1 {
		return no("any of several conditions")
	}
	name := r.Name
	if name == "" {
		// Outlook needs a name; the first value is what the person typed.
		name = r.Conditions[0].Value
	}
	out := graphRule{DisplayName: name, Sequence: sequence, IsEnabled: r.On}
	var cond, except graphPredicates
	for _, c := range r.Conditions {
		p := &cond
		if c.Op == sieve.OpNotContains {
			p = &except
		}
		var slot *[]string
		var addresses *[]graphRecipient
		switch {
		case c.Op == sieve.OpIs && c.Field == sieve.FieldFrom:
			addresses = &p.FromAddresses
		case c.Op == sieve.OpIs && c.Field == sieve.FieldToCc:
			addresses = &p.SentToAddresses
		case c.Op == sieve.OpIs:
			return no(c.Field + " is")
		case c.Field == sieve.FieldFrom:
			slot = &p.SenderContains
		case c.Field == sieve.FieldToCc:
			slot = &p.RecipientContains
		case c.Field == sieve.FieldSubject:
			slot = &p.SubjectContains
		default:
			slot = &p.HeaderContains
		}
		if addresses != nil {
			if len(*addresses) > 0 {
				return no("two conditions of one kind")
			}
			*addresses = recipients(c.Value)
			continue
		}
		if len(*slot) > 0 {
			return no("two conditions of one kind")
		}
		*slot = []string{c.Value}
	}
	if !reflect.DeepEqual(cond, graphPredicates{}) {
		out.Conditions = &cond
	}
	if !reflect.DeepEqual(except, graphPredicates{}) {
		out.Exceptions = &except
	}
	for _, a := range r.Actions {
		switch a.Type {
		case sieve.ActionMove:
			if out.Actions.MoveToFolder = folderID(folders, a.Folder); out.Actions.MoveToFolder == "" {
				return no("move to " + a.Folder)
			}
		case sieve.ActionRead:
			out.Actions.MarkAsRead = true
		case sieve.ActionDelete:
			out.Actions.Delete = true
		case sieve.ActionForward:
			out.Actions.ForwardTo = append(out.Actions.ForwardTo, recipients(a.Address)...)
		case sieve.ActionStop:
			out.Actions.StopProcessingRules = true
		default:
			return no(a.Type)
		}
	}
	return out, nil
}

// known are the predicates and actions Eigenpost reads; any other one set makes a rule foreign.
var (
	knownPredicates = map[string]bool{"senderContains": true, "recipientContains": true, "subjectContains": true,
		"headerContains": true, "fromAddresses": true, "sentToAddresses": true}
	knownActions = map[string]bool{"moveToFolder": true, "markAsRead": true, "delete": true, "forwardTo": true, "stopProcessingRules": true}
)

// decodeKnown decodes the set members of raw into out; false when one is set that known lacks.
func decodeKnown(raw map[string]json.RawMessage, known map[string]bool, out any) bool {
	set := map[string]json.RawMessage{}
	for k, v := range raw {
		switch strings.TrimSpace(string(v)) {
		case "null", "false", "[]", "{}", `""`:
			continue
		}
		if !known[k] {
			return false
		}
		set[k] = v
	}
	b, err := json.Marshal(set)
	return err == nil && json.NewDecoder(bytes.NewReader(b)).Decode(out) == nil
}

// graphRuleOf is raw as a rule the editor can express; false when it can't.
func graphRuleOf(raw graphRuleRead, folders map[string]string) (sieve.Rule, bool) {
	var cond, except graphPredicates
	var actions graphActions
	if !decodeKnown(raw.Conditions, knownPredicates, &cond) || !decodeKnown(raw.Exceptions, knownPredicates, &except) ||
		!decodeKnown(raw.Actions, knownActions, &actions) || len(except.FromAddresses)+len(except.SentToAddresses) > 0 {
		return sieve.Rule{}, false
	}
	r := sieve.Rule{ID: raw.ID, Name: raw.DisplayName, On: raw.IsEnabled, Match: sieve.MatchAll}
	ok := true
	add := func(field, op string, values []string) {
		switch len(values) {
		case 0:
		case 1:
			r.Conditions = append(r.Conditions, sieve.Condition{Field: field, Op: op, Value: values[0]})
		default:
			ok = false
		}
	}
	addresses := func(list []graphRecipient) []string {
		var out []string
		for _, a := range list {
			out = append(out, a.EmailAddress.Address)
		}
		return out
	}
	add(sieve.FieldFrom, sieve.OpIs, addresses(cond.FromAddresses))
	add(sieve.FieldFrom, sieve.OpContains, cond.SenderContains)
	add(sieve.FieldToCc, sieve.OpIs, addresses(cond.SentToAddresses))
	add(sieve.FieldToCc, sieve.OpContains, cond.RecipientContains)
	add(sieve.FieldSubject, sieve.OpContains, cond.SubjectContains)
	add(sieve.FieldList, sieve.OpContains, cond.HeaderContains)
	add(sieve.FieldFrom, sieve.OpNotContains, except.SenderContains)
	add(sieve.FieldToCc, sieve.OpNotContains, except.RecipientContains)
	add(sieve.FieldSubject, sieve.OpNotContains, except.SubjectContains)
	add(sieve.FieldList, sieve.OpNotContains, except.HeaderContains)

	if actions.MoveToFolder != "" {
		name := ""
		for path, id := range folders {
			if id == actions.MoveToFolder {
				name = path
			}
		}
		if name == "" {
			return sieve.Rule{}, false
		}
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionMove, Folder: name})
	}
	if actions.MarkAsRead {
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionRead})
	}
	if actions.Delete {
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionDelete})
	}
	for _, address := range addresses(actions.ForwardTo) {
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionForward, Address: address})
	}
	if actions.StopProcessingRules {
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionStop})
	}
	return r, ok && expressible(r)
}
