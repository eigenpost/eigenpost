package mailfeatures

import (
	"context"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/sieve"
)

const (
	gmailFilters = "/gmail/v1/users/me/settings/filters"
	gmailLabels  = "/gmail/v1/users/me/labels"
)

// GmailRules is a Google account's filters: Gmail's own (scope gmail.settings.basic). Gmail has
// no names, no rule that is off, no order and no stop: every filter applies.
type GmailRules struct {
	api apiClient
}

// NewGmailRules calls base (GmailBaseURL outside tests) with the account's token; a nil client
// gets a default one.
func NewGmailRules(base string, token TokenSource, client *http.Client) GmailRules {
	return GmailRules{api: newAPIClient(base, token, client)}
}

// GmailRulesUnavailable is what Gmail's filters can't do: its words match words, never a whole
// value, and a filter can't hold several conditions on one field joined by "or".
var GmailRulesUnavailable = map[string]string{
	sieve.ActionStop: "google", "from.is": "google", "to_cc.is": "google", "subject.is": "google", "list.is": "google",
	"any": "google", "name": "google", "on": "google", "order": "google",
}

// Capabilities is GmailRulesUnavailable.
func (GmailRules) Capabilities() map[string]string { return GmailRulesUnavailable }

type gmailFilter struct {
	ID       string        `json:"id,omitempty"`
	Criteria gmailCriteria `json:"criteria"`
	Action   gmailAction   `json:"action"`
}

type gmailCriteria struct {
	From           string `json:"from,omitempty"`
	To             string `json:"to,omitempty"`
	Subject        string `json:"subject,omitempty"`
	Query          string `json:"query,omitempty"`
	NegatedQuery   string `json:"negatedQuery,omitempty"`
	HasAttachment  bool   `json:"hasAttachment,omitempty"`
	ExcludeChats   bool   `json:"excludeChats,omitempty"`
	Size           int64  `json:"size,omitempty"`
	SizeComparison string `json:"sizeComparison,omitempty"`
}

type gmailAction struct {
	AddLabelIDs    []string `json:"addLabelIds,omitempty"`
	RemoveLabelIDs []string `json:"removeLabelIds,omitempty"`
	Forward        string   `json:"forward,omitempty"`
}

type gmailLabel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// List reads every filter.
func (g GmailRules) List(ctx context.Context) (RuleSet, error) {
	filters, labels, err := g.read(ctx)
	if err != nil {
		return RuleSet{}, err
	}
	set := RuleSet{Rules: []sieve.Rule{}, Foreign: []ForeignRule{}}
	for _, f := range filters {
		if r, ok := gmailRuleOf(f, labels); ok {
			set.Rules = append(set.Rules, r)
		} else {
			set.Foreign = append(set.Foreign, ForeignRule{ID: f.ID, Description: gmailDescription(f)})
		}
	}
	return set, nil
}

// Replace creates the new and changed filters, then deletes the ones changed or gone: Gmail
// can't update a filter.
func (g GmailRules) Replace(ctx context.Context, rules []sieve.Rule, keep []string) (RuleSet, error) {
	filters, labels, err := g.read(ctx)
	if err != nil {
		return RuleSet{}, err
	}
	built := make([]gmailFilter, len(rules))
	for i, r := range rules {
		if built[i], err = gmailFilterOf(r, labels); err != nil {
			return RuleSet{}, err
		}
	}
	existing := map[string]gmailFilter{}
	var foreign []ForeignRule
	for _, f := range filters {
		if _, ok := gmailRuleOf(f, labels); ok {
			existing[f.ID] = f
		} else {
			foreign = append(foreign, ForeignRule{ID: f.ID})
		}
	}
	stays := kept{}
	stays.keepForeign(foreign, keep)
	for i, r := range rules {
		f, ok := existing[r.ID]
		if !ok || stays[r.ID] {
			continue
		}
		old, _ := gmailRuleOf(f, labels)
		if before, err := gmailFilterOf(old, labels); err == nil && reflect.DeepEqual(before, built[i]) {
			stays[r.ID] = true
		}
	}
	// New filters first, old ones after: a failure partway leaves a duplicate, never a lost filter.
	for i, r := range rules {
		if _, ok := existing[r.ID]; ok && stays[r.ID] {
			continue
		}
		if err := g.api.do(ctx, http.MethodPost, gmailFilters, built[i], nil); err != nil {
			return RuleSet{}, err
		}
	}
	for _, f := range filters {
		if !stays[f.ID] {
			if err := g.api.do(ctx, http.MethodDelete, gmailFilters+"/"+url.PathEscape(f.ID), nil, nil); err != nil {
				return RuleSet{}, err
			}
		}
	}
	return g.List(ctx)
}

// read is the filters and the labels they name.
func (g GmailRules) read(ctx context.Context) ([]gmailFilter, []gmailLabel, error) {
	var filters struct {
		Filter []gmailFilter `json:"filter"`
	}
	if err := g.api.do(ctx, http.MethodGet, gmailFilters, nil, &filters); err != nil {
		return nil, nil, err
	}
	var labels struct {
		Labels []gmailLabel `json:"labels"`
	}
	if err := g.api.do(ctx, http.MethodGet, gmailLabels, nil, &labels); err != nil {
		return nil, nil, err
	}
	return filters.Filter, labels.Labels, nil
}

// gmailWord is the search word for each condition field; To and Cc are two.
var gmailWord = map[string]string{sieve.FieldFrom: "from", sieve.FieldSubject: "subject", sieve.FieldList: "list"}

// gmailTerm is word:value as Gmail's search reads it, the value quoted when it is more than one
// word; false for a value Gmail's search can't quote.
func gmailTerm(word, value string) (string, bool) {
	if strings.Contains(value, `"`) {
		return "", false
	}
	if value == "" || strings.ContainsAny(value, " (){}:") {
		value = `"` + value + `"`
	}
	return word + ":" + value, true
}

// gmailNegated is the negated query for a not_contains condition.
func gmailNegated(c sieve.Condition) (string, bool) {
	if c.Field == sieve.FieldToCc {
		to, okTo := gmailTerm("to", c.Value)
		cc, okCc := gmailTerm("cc", c.Value)
		return "{" + to + " " + cc + "}", okTo && okCc
	}
	return gmailTerm(gmailWord[c.Field], c.Value)
}

// termValue is the value of word:value, unquoted; "" when q isn't one.
func termValue(q, word string) string {
	rest, ok := strings.CutPrefix(q, word+":")
	if !ok {
		return ""
	}
	if len(rest) >= 2 && rest[0] == '"' && rest[len(rest)-1] == '"' {
		return rest[1 : len(rest)-1]
	}
	return rest
}

// readGmailNegated is the not_contains condition q was written for, if it was one.
func readGmailNegated(q string) (sieve.Condition, bool) {
	for _, field := range []string{sieve.FieldFrom, sieve.FieldToCc, sieve.FieldSubject, sieve.FieldList} {
		value := termValue(q, gmailWord[field])
		if field == sieve.FieldToCc {
			// {to:V cc:V}: both halves name the same value, so the first half is known by length.
			inner := strings.TrimSuffix(strings.TrimPrefix(q, "{"), "}")
			if n := (len(inner) - len("to: cc:")) / 2; n >= 0 && len("to:")+n <= len(inner) {
				value = termValue(inner[:len("to:")+n], "to")
			}
		}
		c := sieve.Condition{Field: field, Op: sieve.OpNotContains, Value: value}
		if term, ok := gmailNegated(c); ok && value != "" && term == q {
			return c, true
		}
	}
	return sieve.Condition{}, false
}

// gmailFilterOf is the filter Gmail keeps for r, or an *UnavailableError.
func gmailFilterOf(r sieve.Rule, labels []gmailLabel) (gmailFilter, error) {
	no := func(what string) (gmailFilter, error) {
		return gmailFilter{}, &UnavailableError{What: what, Owner: "google"}
	}
	if !r.On {
		return no("a rule that is off")
	}
	if r.Match == sieve.MatchAny && len(r.Conditions) > 1 {
		return no("any of several conditions")
	}
	var f gmailFilter
	for _, c := range r.Conditions {
		var slot *string
		value := c.Value
		switch {
		case c.Op == sieve.OpIs:
			return no(c.Field + " is")
		case c.Op == sieve.OpNotContains:
			slot = &f.Criteria.NegatedQuery
			q, ok := gmailNegated(c)
			if !ok {
				return no("a value with quotes")
			}
			value = q
		case c.Field == sieve.FieldFrom:
			slot = &f.Criteria.From
		case c.Field == sieve.FieldToCc:
			slot = &f.Criteria.To
		case c.Field == sieve.FieldSubject:
			slot = &f.Criteria.Subject
		default:
			slot = &f.Criteria.Query
			q, ok := gmailTerm("list", c.Value)
			if !ok {
				return no("a value with quotes")
			}
			value = q
		}
		if *slot != "" {
			return no("two conditions of one kind")
		}
		*slot = value
	}
	for _, a := range r.Actions {
		switch a.Type {
		case sieve.ActionMove:
			id := ""
			for _, l := range labels {
				if l.Type == "user" && strings.EqualFold(l.Name, a.Folder) {
					id = l.ID
				}
			}
			if id == "" {
				return no("move to " + a.Folder)
			}
			f.Action.AddLabelIDs = append(f.Action.AddLabelIDs, id)
			f.Action.RemoveLabelIDs = append(f.Action.RemoveLabelIDs, "INBOX")
		case sieve.ActionRead:
			f.Action.RemoveLabelIDs = append(f.Action.RemoveLabelIDs, "UNREAD")
		case sieve.ActionFlag:
			f.Action.AddLabelIDs = append(f.Action.AddLabelIDs, "STARRED")
		case sieve.ActionDelete:
			f.Action.AddLabelIDs = append(f.Action.AddLabelIDs, "TRASH")
		case sieve.ActionForward:
			if f.Action.Forward != "" {
				return no("two forwards")
			}
			f.Action.Forward = a.Address
		default:
			return no(a.Type)
		}
	}
	// In one order, so a filter read back compares equal to the one written.
	slices.Sort(f.Action.AddLabelIDs)
	slices.Sort(f.Action.RemoveLabelIDs)
	return f, nil
}

// gmailRuleOf is f as a rule the editor can express; false when it can't.
func gmailRuleOf(f gmailFilter, labels []gmailLabel) (sieve.Rule, bool) {
	c := f.Criteria
	if c.HasAttachment || c.ExcludeChats || c.Size != 0 {
		return sieve.Rule{}, false
	}
	r := sieve.Rule{ID: f.ID, On: true, Match: sieve.MatchAll}
	for _, pair := range [][2]string{{sieve.FieldFrom, c.From}, {sieve.FieldToCc, c.To}, {sieve.FieldSubject, c.Subject}} {
		if pair[1] != "" {
			r.Conditions = append(r.Conditions, sieve.Condition{Field: pair[0], Op: sieve.OpContains, Value: pair[1]})
		}
	}
	if c.Query != "" {
		value := termValue(c.Query, "list")
		if term, ok := gmailTerm("list", value); !ok || value == "" || term != c.Query {
			return sieve.Rule{}, false
		}
		r.Conditions = append(r.Conditions, sieve.Condition{Field: sieve.FieldList, Op: sieve.OpContains, Value: value})
	}
	if c.NegatedQuery != "" {
		cond, ok := readGmailNegated(c.NegatedQuery)
		if !ok {
			return sieve.Rule{}, false
		}
		r.Conditions = append(r.Conditions, cond)
	}

	a := f.Action
	removes := map[string]bool{}
	for _, id := range a.RemoveLabelIDs {
		removes[id] = true
	}
	moved := false
	for _, id := range a.AddLabelIDs {
		switch id {
		case "STARRED":
			r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionFlag})
		case "TRASH":
			r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionDelete})
		default:
			name := ""
			for _, l := range labels {
				if l.ID == id && l.Type == "user" {
					name = l.Name
				}
			}
			// A label kept beside the inbox is a copy, which the editor has no word for.
			if name == "" || !removes["INBOX"] || moved {
				return sieve.Rule{}, false
			}
			moved = true
			r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionMove, Folder: name})
		}
	}
	for id := range removes {
		if id != "UNREAD" && (id != "INBOX" || !moved) {
			return sieve.Rule{}, false
		}
	}
	if removes["UNREAD"] {
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionRead})
	}
	if a.Forward != "" {
		r.Actions = append(r.Actions, sieve.Action{Type: sieve.ActionForward, Address: a.Forward})
	}
	return r, expressible(r)
}

// gmailDescription is a filter in Gmail's own search words, for a rule shown read-only.
func gmailDescription(f gmailFilter) string {
	c := f.Criteria
	var words []string
	for _, pair := range [][2]string{{"from", c.From}, {"to", c.To}, {"subject", c.Subject}} {
		if pair[1] != "" {
			words = append(words, pair[0]+":("+pair[1]+")")
		}
	}
	if c.Query != "" {
		words = append(words, c.Query)
	}
	if c.NegatedQuery != "" {
		words = append(words, "-("+c.NegatedQuery+")")
	}
	if c.HasAttachment {
		words = append(words, "has:attachment")
	}
	if c.Size != 0 {
		word := "larger"
		if c.SizeComparison == "smaller" {
			word = "smaller"
		}
		words = append(words, word+":"+strconv.FormatInt(c.Size, 10))
	}
	return strings.Join(words, " ")
}
