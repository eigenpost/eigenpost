// Package mailfeatures keeps an account's features that live beside its mail, wherever its server
// keeps them: in Sieve on the account's ManageSieve server, or in Gmail's or Microsoft Graph's
// settings for an account signed in through Google or Microsoft. Each feature is one interface
// with one implementation per backend, chosen by how the account signs in.
package mailfeatures

import (
	"context"
	"errors"

	"github.com/eigenpost/eigenpost/core/server/sieve"
)

// AutoReply reads and writes one account's auto-reply.
type AutoReply interface {
	Get(ctx context.Context) (AutoReplyState, error)
	// Put saves a and returns the auto-reply as read back.
	Put(ctx context.Context, a sieve.AutoReply) (AutoReplyState, error)
}

// AutoReplyState is an auto-reply as its backend keeps it.
type AutoReplyState struct {
	sieve.AutoReply
	// Available is false when the account's server has no auto-reply at all.
	Available bool
	// Dates is whether a first and last day can be set.
	Dates bool
	// Unavailable names the fields the backend doesn't keep, each with who
	// decides it instead: "google" or "microsoft". Nil when it keeps every field.
	Unavailable map[string]string
}

var (
	// ErrUnsupported means the account's server has no auto-reply.
	ErrUnsupported = errors.New("mailfeatures: the server has no auto-reply")
	// ErrNoDates means the server can't limit the auto-reply to dates.
	ErrNoDates = errors.New("mailfeatures: the server does not support dates")
	// ErrBothDates means the backend takes a first and a last day together or neither.
	ErrBothDates = errors.New("mailfeatures: the first and last day go together")
)

// defaultDays is how often a sender is answered when nothing says otherwise.
const defaultDays = 7
