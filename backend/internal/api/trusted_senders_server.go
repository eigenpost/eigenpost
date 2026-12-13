package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/eigenpost/webmail/backend/internal/auth"
)

// TrustedSendersEntry is the METADATA entry, on mailbox "" of a person's
// primary account, that holds their trusted senders on a mail server that
// keeps them with the account: one lower-case address per line.
const TrustedSendersEntry = "/private/vendor/eigenpost/trusted-senders"

// MaxTrustedSenders is how many addresses the entry holds at most.
const MaxTrustedSenders = 1000

// ErrTooManyTrustedSenders refuses an address beyond MaxTrustedSenders
// (400 too_many).
var ErrTooManyTrustedSenders = errors.New("api: trusted senders: too many")

// trustedSendersKept is how long a list read from the mail server is
// served without asking it again. Changes made here update it at once;
// shortcut: another install's changes show after this, per-session invalidation if that is ever too slow.
const trustedSendersKept = 5 * time.Minute

// AccountMetadata is a session to an account's mail server, for its
// METADATA entries; *pool.Lease and *imap.Session are ones.
type AccountMetadata interface {
	MetadataAvailable(ctx context.Context) (bool, error)
	GetMetadata(ctx context.Context, entry string) ([]byte, bool, error)
	SetMetadata(ctx context.Context, entry string, value []byte) error
	Close(ctx context.Context) error
}

// OpenAccountMetadata opens a session to the User's primary account when
// that account's server may keep the trusted senders (Eigenpost's own mail
// server); nil and no error for every other account.
type OpenAccountMetadata func(ctx context.Context, userID string) (AccountMetadata, error)

// MailServerTrustedSenders keeps a User's trusted senders on their primary
// account's mail server when it is Eigenpost's own and offers METADATA,
// and in store for everyone else, exactly as before.
type MailServerTrustedSenders struct {
	store TrustedSenderStore
	open  OpenAccountMetadata
	now   func() time.Time

	mu    sync.Mutex
	known map[string]keptTrustedSenders // by User ID; only lists on a mail server
}

type keptTrustedSenders struct {
	addresses []string
	at        time.Time
}

var _ TrustedSenderStore = (*MailServerTrustedSenders)(nil)

// NewMailServerTrustedSenders picks, per User, between their mail server
// (through open) and store.
func NewMailServerTrustedSenders(store TrustedSenderStore, open OpenAccountMetadata) *MailServerTrustedSenders {
	return &MailServerTrustedSenders{store: store, open: open, now: time.Now, known: map[string]keptTrustedSenders{}}
}

// ListTrustedSenders lists the User's trusted senders, sorted. Those on a
// mail server carry no CreatedAt: the entry keeps addresses only.
func (m *MailServerTrustedSenders) ListTrustedSenders(ctx context.Context, userID string) ([]auth.TrustedSender, error) {
	if addresses, ok := m.kept(userID); ok {
		return trustedSendersOf(addresses), nil
	}
	var addresses []string
	onServer, err := m.onServer(ctx, userID, func(md AccountMetadata) error {
		var err error
		addresses, err = readTrustedSenders(ctx, md)
		if err == nil {
			m.keep(userID, addresses)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if !onServer {
		return m.store.ListTrustedSenders(ctx, userID)
	}
	return trustedSendersOf(addresses), nil
}

// AddTrustedSender adds a normalised address; ErrTooManyTrustedSenders when
// the list on the mail server is full.
func (m *MailServerTrustedSenders) AddTrustedSender(ctx context.Context, userID string, address string) error {
	return m.change(ctx, userID, func(list []string) ([]string, error) {
		i, found := slices.BinarySearch(list, address)
		if found {
			return list, nil
		}
		if len(list) >= MaxTrustedSenders {
			return nil, ErrTooManyTrustedSenders
		}
		return slices.Insert(slices.Clone(list), i, address), nil
	}, m.store.AddTrustedSender, address)
}

// RemoveTrustedSender removes an address, if it is there.
func (m *MailServerTrustedSenders) RemoveTrustedSender(ctx context.Context, userID string, address string) error {
	return m.change(ctx, userID, func(list []string) ([]string, error) {
		return slices.DeleteFunc(slices.Clone(list), func(a string) bool { return a == address }), nil
	}, m.store.RemoveTrustedSender, address)
}

// change edits the list on the mail server, read afresh so another
// install's changes aren't lost, writing it only when it changed; or makes
// the change in the store for a User whose list isn't on one.
func (m *MailServerTrustedSenders) change(ctx context.Context, userID string, edit func([]string) ([]string, error), inStore func(context.Context, string, string) error, address string) error {
	onServer, err := m.onServer(ctx, userID, func(md AccountMetadata) error {
		list, err := readTrustedSenders(ctx, md)
		if err != nil {
			return err
		}
		next, err := edit(list)
		if err != nil {
			return err
		}
		if !slices.Equal(next, list) {
			var value []byte // nil removes the entry when the list is empty
			if len(next) > 0 {
				value = []byte(strings.Join(next, "\n"))
			}
			if err := md.SetMetadata(ctx, TrustedSendersEntry, value); err != nil {
				m.forget(userID)
				return err
			}
		}
		m.keep(userID, next)
		return nil
	})
	if err != nil || onServer {
		return err
	}
	return inStore(ctx, userID, address)
}

// onServer runs fn on a session to the User's primary account when its
// server keeps their list, and reports whether it did.
func (m *MailServerTrustedSenders) onServer(ctx context.Context, userID string, fn func(AccountMetadata) error) (onServer bool, err error) {
	if m.open == nil {
		return false, nil
	}
	md, err := m.open(ctx, userID)
	if err != nil || md == nil {
		return false, err
	}
	defer func() { err = errors.Join(err, md.Close(ctx)) }()
	available, err := md.MetadataAvailable(ctx)
	if err != nil || !available {
		return false, err
	}
	return true, fn(md)
}

// readTrustedSenders reads the entry: addresses one per line, lower-cased,
// sorted and without repeats, whatever another client wrote.
func readTrustedSenders(ctx context.Context, md AccountMetadata) ([]string, error) {
	value, _, err := md.GetMetadata(ctx, TrustedSendersEntry)
	if err != nil {
		return nil, err
	}
	addresses := strings.Fields(strings.ToLower(string(value)))
	slices.Sort(addresses)
	return slices.Compact(addresses), nil
}

func trustedSendersOf(addresses []string) []auth.TrustedSender {
	out := make([]auth.TrustedSender, 0, len(addresses))
	for _, a := range addresses {
		out = append(out, auth.TrustedSender{Address: a})
	}
	return out
}

func (m *MailServerTrustedSenders) kept(userID string) ([]string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k, ok := m.known[userID]
	if !ok || m.now().Sub(k.at) >= trustedSendersKept {
		return nil, false
	}
	return k.addresses, true
}

func (m *MailServerTrustedSenders) keep(userID string, addresses []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.known[userID] = keptTrustedSenders{addresses: addresses, at: m.now()}
}

func (m *MailServerTrustedSenders) forget(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.known, userID)
}
