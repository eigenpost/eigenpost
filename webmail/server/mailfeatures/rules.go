package mailfeatures

import (
	"context"
	"errors"
	"fmt"

	"github.com/eigenpost/eigenpost/core/server/sieve"
)

// Rules reads and replaces one account's filter rules where its provider keeps them. The
// provider's list is the truth: rule ids are the provider's, and nothing is stored beside it.
type Rules interface {
	// List reads every rule: the ones Eigenpost's editor can express, and the rest as foreign.
	List(ctx context.Context) (RuleSet, error)
	// Replace makes rules the account's rules, in order, keeps the foreign rules whose ids are in
	// keep (every one when keep is nil), and returns the rules as read back. A rule the provider
	// can't keep is an *UnavailableError, before anything is changed.
	Replace(ctx context.Context, rules []sieve.Rule, keep []string) (RuleSet, error)
	// Capabilities names what the provider can't do, each with who decides it instead ("google",
	// "microsoft"): an action type, a "<field>.<op>" condition, "any" (match any of several
	// conditions), "name", "on" (turning a rule off) or "order".
	Capabilities() map[string]string
}

// RuleSet is an account's rules as its provider keeps them.
type RuleSet struct {
	Rules []sieve.Rule
	// Foreign are the rules the editor can't express: read-only, deletable.
	Foreign []ForeignRule
}

// ForeignRule is a rule made at the provider that Eigenpost shows but doesn't edit.
type ForeignRule struct {
	ID string `json:"id"`
	// Description is the rule as the provider names it: Outlook's name, Gmail's search words.
	Description string `json:"description"`
}

// UnavailableError is part of a rule the provider can't keep.
type UnavailableError struct {
	// What names it, for the person: an action, a condition, "any", "on".
	What string
	// Owner is "google" or "microsoft".
	Owner string
}

func (e *UnavailableError) Error() string {
	return fmt.Sprintf("mailfeatures: %s can't keep %s", e.Owner, e.What)
}

// ErrRejected means the provider refused what was sent (a 400), such as a forward to an address
// Gmail hasn't verified. It wraps provider.ErrUnavailable for callers that tell only that apart.
var ErrRejected = errors.New("mailfeatures: the provider refused the request")

// expressible reports whether r is a rule the editor can show and save as it is.
func expressible(r sieve.Rule) bool {
	return sieve.ValidateRules([]sieve.Rule{r}) == nil
}

// kept is the plan's choice for each existing rule: the ids that stay as they are.
type kept map[string]bool

// keepForeign marks the foreign ids to keep: every one when keep is nil.
func (k kept) keepForeign(foreign []ForeignRule, keep []string) {
	want := map[string]bool{}
	for _, id := range keep {
		want[id] = true
	}
	for _, f := range foreign {
		if keep == nil || want[f.ID] {
			k[f.ID] = true
		}
	}
}
