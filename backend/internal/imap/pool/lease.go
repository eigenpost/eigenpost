package pool

import (
	"context"
	"errors"
	"io"
	"sync"

	"github.com/eigenpost/webmail/backend/internal/conversation"
	"github.com/eigenpost/webmail/backend/internal/imap"
)

// errLeaseClosed is returned by every method of a Lease after Close.
var errLeaseClosed = errors.New("imap pool: lease already closed")

// errPooledConnect is returned by Lease.Connect: a pooled session is
// already logged in, and its credentials are part of its pool key.
var errPooledConnect = errors.New("imap pool: a leased session is already connected")

// Lease is one request's exclusive use of one pooled session. It
// implements imap.Engine by forwarding to the session; Close gives the
// session back to the pool instead of logging out.
//
// Every call reports its outcome to the account's health (health.go): a
// success marks the server reachable, a failure of the connection itself
// (Session.ConnectionFailed) marks it unreachable. When the account goes
// unreachable, down is cancelled: the call in flight fails at once, as do
// later ones, with an *imap.ErrUnavailable wrapping ErrNotAnswering.
type Lease struct {
	p    *Pool
	slot *accountSlot
	s    *imap.Session

	// down ends when the account goes unreachable, or the lease closes.
	down       context.Context
	downCancel context.CancelCauseFunc
	canceler   *canceler

	mu     sync.Mutex
	closed bool
}

var _ imap.Engine = (*Lease)(nil)

// newLease lends s from slot. A lease made while the account is already
// unreachable starts cancelled.
//
// A command of the lease that makes no progress for StallAfter starts an
// early probe of the account on another connection (probe.go).
func (p *Pool) newLease(slot *accountSlot, s *imap.Session) *Lease {
	s.OnStall(p.cfg.StallAfter, func() { p.earlyProbe(slot) })
	l := &Lease{p: p, slot: slot, s: s}
	l.down, l.downCancel = context.WithCancelCause(context.Background())
	p.mu.Lock()
	l.canceler = p.addCancelerLocked(slot, l.downCancel)
	p.mu.Unlock()
	return l
}

// session returns the leased session, or errLeaseClosed after Close.
func (l *Lease) session() (*imap.Session, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, errLeaseClosed
	}
	return l.s, nil
}

// call is one Lease method call in flight, between begin and end.
type call struct {
	l      *Lease
	s      *imap.Session
	parent context.Context // the caller's
	ctx    context.Context // parent, also ended when the account goes unreachable
	cancel context.CancelCauseFunc
	stop   func() bool
	epoch  uint64 // the account's health when the call began (healthEpoch)
}

// begin starts a call: the leased session and a context that also ends
// when the account goes unreachable. It fails at once on a closed lease or
// an account already found unreachable.
func (l *Lease) begin(parent context.Context) (*call, error) {
	s, err := l.session()
	if err != nil {
		return nil, err
	}
	if l.down.Err() != nil {
		return nil, notAnswering()
	}
	epoch := l.p.healthEpoch(l.slot.accountID)
	ctx, cancel := context.WithCancelCause(parent)
	stop := context.AfterFunc(l.down, func() { cancel(context.Cause(l.down)) })
	return &call{l: l, s: s, parent: parent, ctx: ctx, cancel: cancel, stop: stop, epoch: epoch}, nil
}

// end finishes a call with its error and returns the error for the caller:
// the account's health learns the outcome, and a call cut short because the
// account went unreachable reports that, not a cancellation. The caller
// giving up changes nothing.
//
// The account going unreachable is read from the lease itself, not from
// the call's context: that context ends a moment later (context.AfterFunc
// runs on its own goroutine), and a result reached in between must not
// count as an answer after the outage began.
func (c *call) end(err error) error {
	c.stop()
	byHealth := c.parent.Err() == nil && errors.Is(context.Cause(c.l.down), ErrNotAnswering)
	c.cancel(nil)
	accountID := c.l.slot.accountID
	switch {
	case byHealth:
		if err != nil {
			return notAnswering()
		}
	case err == nil:
		c.l.p.markReachable(accountID, c.epoch)
	case c.parent.Err() != nil:
		// The caller gave up; not the server's fault.
	case imap.IsMalformedResponse(err):
		// The server answered, in a form go-imap could not decode: one
		// odd message, not a server gone away. The broken connection is
		// replaced when the lease ends.
	case c.s.ConnectionFailed():
		c.l.p.markUnreachable(accountID)
	}
	return err
}

// endBulk is end for the bulk calls: the first failure is the outcome,
// and every failure becomes the unreachable error when the account went
// unreachable during the call.
func (c *call) endBulk(results []imap.BulkResult) []imap.BulkResult {
	var first error
	for _, r := range results {
		if r.Err != nil {
			first = r.Err
			break
		}
	}
	if err := c.end(first); err != first {
		for i := range results {
			if results[i].Err != nil {
				results[i].Err = err
			}
		}
	}
	return results
}

// check closes every session of the account when the server demanded
// re-authentication.
func (l *Lease) check(err error) {
	var reauth *imap.ErrReauthRequired
	if err != nil && errors.As(err, &reauth) {
		if cerr := l.p.CloseAccount(context.Background(), l.slot.accountID); cerr != nil {
			l.p.cfg.Logger.Warn("imap pool: closing sessions after reauth failed", "accountID", l.slot.accountID, "error", cerr)
		}
	}
}

// Close returns the session to the pool (or closes it, when it is no
// longer usable or its account is being closed). Safe to call more than
// once; later calls do nothing.
func (l *Lease) Close(ctx context.Context) error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	l.mu.Unlock()
	l.p.removeCanceler(l.slot, l.canceler)
	l.downCancel(nil)
	l.p.release(l.slot, l.s)
	return nil
}

// Connect is not allowed on a leased session; see errPooledConnect.
func (l *Lease) Connect(ctx context.Context, cfg imap.SessionConfig) error {
	return errPooledConnect
}

// run is one call on the leased session: begin, f, then end and check, in
// that order.
func (l *Lease) run(ctx context.Context, f func(*imap.Session, context.Context) error) error {
	c, err := l.begin(ctx)
	if err != nil {
		return err
	}
	err = c.end(f(c.s, c.ctx))
	l.check(err)
	return err
}

// do is run for a call with one result besides the error.
func do[T any](l *Lease, ctx context.Context, f func(*imap.Session, context.Context) (T, error)) (T, error) {
	var v T
	err := l.run(ctx, func(s *imap.Session, ctx context.Context) (err error) {
		v, err = f(s, ctx)
		return err
	})
	return v, err
}

// do2 is run for a call with two results besides the error.
func do2[A, B any](l *Lease, ctx context.Context, f func(*imap.Session, context.Context) (A, B, error)) (A, B, error) {
	var a A
	var b B
	err := l.run(ctx, func(s *imap.Session, ctx context.Context) (err error) {
		a, b, err = f(s, ctx)
		return err
	})
	return a, b, err
}

func (l *Lease) ListFolders(ctx context.Context) ([]imap.Folder, bool, error) {
	return do2(l, ctx, (*imap.Session).ListFolders)
}

func (l *Lease) ListMessages(ctx context.Context, folder string, window imap.FetchWindow) ([]imap.MessageSummary, uint32, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) ([]imap.MessageSummary, uint32, error) {
		return s.ListMessages(ctx, folder, window)
	})
}

func (l *Lease) FetchMessagesByUID(ctx context.Context, folder string, uids []uint32, deferPreviews bool) ([]imap.MessageSummary, uint32, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) ([]imap.MessageSummary, uint32, error) {
		return s.FetchMessagesByUID(ctx, folder, uids, deferPreviews)
	})
}

func (l *Lease) FetchBodyPart(ctx context.Context, folder string, uid, uidValidity uint32, partPath string) (io.ReadCloser, imap.BodyPartMeta, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) (io.ReadCloser, imap.BodyPartMeta, error) {
		return s.FetchBodyPart(ctx, folder, uid, uidValidity, partPath)
	})
}

func (l *Lease) FetchStructure(ctx context.Context, folder string, uid, uidValidity uint32) (imap.MessageStructure, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.MessageStructure, error) {
		return s.FetchStructure(ctx, folder, uid, uidValidity)
	})
}

func (l *Lease) FetchAttachedStructure(ctx context.Context, folder string, uid, uidValidity uint32, partPath string) (imap.MessageStructure, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.MessageStructure, error) {
		return s.FetchAttachedStructure(ctx, folder, uid, uidValidity, partPath)
	})
}

func (l *Lease) Capabilities(ctx context.Context) (map[string]bool, error) {
	c, err := l.begin(ctx)
	if err != nil {
		return nil, err
	}
	// Answered from what the session already knows: no server outcome.
	defer c.cancel(nil)
	defer c.stop()
	return c.s.Capabilities(c.ctx)
}

func (l *Lease) SetFlags(ctx context.Context, folder string, uid, uidValidity uint32, add, remove []string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error {
		return s.SetFlags(ctx, folder, uid, uidValidity, add, remove)
	})
}

func (l *Lease) RecentEnvelopes(ctx context.Context, folder string, limit int) ([]imap.EnvelopeAddresses, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) ([]imap.EnvelopeAddresses, error) {
		return s.RecentEnvelopes(ctx, folder, limit)
	})
}

func (l *Lease) MailboxState(ctx context.Context, folder string) (imap.MailboxState, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.MailboxState, error) {
		return s.MailboxState(ctx, folder)
	})
}

func (l *Lease) FolderUIDs(ctx context.Context, folder string, uidValidity uint32) ([]uint32, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) ([]uint32, error) {
		return s.FolderUIDs(ctx, folder, uidValidity)
	})
}

func (l *Lease) ConversationEntries(ctx context.Context, folder string, uidValidity uint32, uids []uint32) ([]conversation.Entry, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) ([]conversation.Entry, error) {
		return s.ConversationEntries(ctx, folder, uidValidity, uids)
	})
}

func (l *Lease) FolderKeywords(ctx context.Context, folder string) (bool, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (bool, error) {
		return s.FolderKeywords(ctx, folder)
	})
}

func (l *Lease) UnseenUIDs(ctx context.Context, folder string, uidValidity, fromUID uint32) ([]uint32, uint32, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) ([]uint32, uint32, error) {
		return s.UnseenUIDs(ctx, folder, uidValidity, fromUID)
	})
}

func (l *Lease) ReplyIDs(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (map[uint32][]string, error) {
		return s.ReplyIDs(ctx, folder, uidValidity, uids)
	})
}

func (l *Lease) ConversationFolders(ctx context.Context) ([]string, error) {
	return do(l, ctx, (*imap.Session).ConversationFolders)
}

func (l *Lease) MutedIDs(ctx context.Context, folder string, ids []string) ([]string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) ([]string, error) {
		return s.MutedIDs(ctx, folder, ids)
	})
}

func (l *Lease) MessageFlags(ctx context.Context, folder string, uidValidity uint32, uids []uint32) (map[uint32][]string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (map[uint32][]string, error) {
		return s.MessageFlags(ctx, folder, uidValidity, uids)
	})
}

func (l *Lease) SpecialFolders(ctx context.Context) (map[imap.SpecialFolder]string, error) {
	return do(l, ctx, (*imap.Session).SpecialFolders)
}

func (l *Lease) SilentFolders(ctx context.Context) ([]string, error) {
	return do(l, ctx, (*imap.Session).SilentFolders)
}

func (l *Lease) PermanentFlags(ctx context.Context, folder string) ([]string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) ([]string, error) {
		return s.PermanentFlags(ctx, folder)
	})
}

func (l *Lease) ResolveSpecialFolder(ctx context.Context, kind imap.SpecialFolder) (string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (string, error) {
		return s.ResolveSpecialFolder(ctx, kind)
	})
}

func (l *Lease) Move(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.DestUID, error) {
		return s.Move(ctx, folder, uid, uidValidity, destFolder)
	})
}

func (l *Lease) Search(ctx context.Context, folder string, q imap.SearchQuery) ([]imap.SearchResult, []imap.SearchFilter, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) ([]imap.SearchResult, []imap.SearchFilter, error) {
		return s.Search(ctx, folder, q)
	})
}

func (l *Lease) CreateFolder(ctx context.Context, parent, name string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.CreateFolder(ctx, parent, name) })
}

func (l *Lease) RenameFolder(ctx context.Context, folder, newName string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.RenameFolder(ctx, folder, newName) })
}

func (l *Lease) DeleteFolder(ctx context.Context, folder string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.DeleteFolder(ctx, folder) })
}

func (l *Lease) SubscribeFolder(ctx context.Context, folder string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.SubscribeFolder(ctx, folder) })
}

func (l *Lease) UnsubscribeFolder(ctx context.Context, folder string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.UnsubscribeFolder(ctx, folder) })
}

func (l *Lease) Copy(ctx context.Context, folder string, uid, uidValidity uint32, destFolder string) (imap.DestUID, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.DestUID, error) {
		return s.Copy(ctx, folder, uid, uidValidity, destFolder)
	})
}

func (l *Lease) PermanentDelete(ctx context.Context, uid, uidValidity uint32) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.PermanentDelete(ctx, uid, uidValidity) })
}

func (l *Lease) DeleteAll(ctx context.Context, folder string, uidValidity, uidNext uint32, progress func(done, total uint32)) (imap.DeleteAllResult, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.DeleteAllResult, error) {
		return s.DeleteAll(ctx, folder, uidValidity, uidNext, progress)
	})
}

func (l *Lease) MoveUIDs(ctx context.Context, folder string, uidValidity uint32, uids []imap.UIDRange, destFolder string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error {
		return s.MoveUIDs(ctx, folder, uidValidity, uids, destFolder)
	})
}

func (l *Lease) MarkAllRead(ctx context.Context, folder string, uidValidity, uidNext uint32) (imap.MarkAllReadResult, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.MarkAllReadResult, error) {
		return s.MarkAllRead(ctx, folder, uidValidity, uidNext)
	})
}

func (l *Lease) SetFlagsUIDs(ctx context.Context, folder string, uidValidity uint32, uids []imap.UIDRange, add, remove []string) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error {
		return s.SetFlagsUIDs(ctx, folder, uidValidity, uids, add, remove)
	})
}

func (l *Lease) BulkSetFlags(ctx context.Context, targets []imap.BulkTarget, add, remove []string) []imap.BulkResult {
	c, err := l.begin(ctx)
	if err != nil {
		return bulkError(targets, err)
	}
	return c.endBulk(c.s.BulkSetFlags(c.ctx, targets, add, remove))
}

func (l *Lease) BulkMove(ctx context.Context, targets []imap.BulkTarget, destFolder string) []imap.BulkResult {
	c, err := l.begin(ctx)
	if err != nil {
		return bulkError(targets, err)
	}
	return c.endBulk(c.s.BulkMove(c.ctx, targets, destFolder))
}

func (l *Lease) BulkDelete(ctx context.Context, targets []imap.BulkTarget) []imap.BulkResult {
	c, err := l.begin(ctx)
	if err != nil {
		return bulkError(targets, err)
	}
	return c.endBulk(c.s.BulkDelete(c.ctx, targets))
}

func (l *Lease) BulkPermanentDelete(ctx context.Context, targets []imap.BulkTarget) []imap.BulkResult {
	c, err := l.begin(ctx)
	if err != nil {
		return bulkError(targets, err)
	}
	return c.endBulk(c.s.BulkPermanentDelete(c.ctx, targets))
}

func (l *Lease) BulkSpam(ctx context.Context, targets []imap.BulkTarget, spam bool, destFolder string) []imap.BulkResult {
	c, err := l.begin(ctx)
	if err != nil {
		return bulkError(targets, err)
	}
	return c.endBulk(c.s.BulkSpam(c.ctx, targets, spam, destFolder))
}

func (l *Lease) EnsureSpecialFolder(ctx context.Context, kind imap.SpecialFolder) (string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (string, error) {
		return s.EnsureSpecialFolder(ctx, kind)
	})
}

func (l *Lease) SaveDraft(ctx context.Context, raw []byte, messageID string) (string, uint32, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) (string, uint32, error) {
		return s.SaveDraft(ctx, raw, messageID)
	})
}

func (l *Lease) ReplaceDraft(ctx context.Context, oldUID uint32, raw []byte, messageID string) (folder string, newUID uint32, removed bool, err error) {
	err = l.run(ctx, func(s *imap.Session, ctx context.Context) (err error) {
		folder, newUID, removed, err = s.ReplaceDraft(ctx, oldUID, raw, messageID)
		return err
	})
	return folder, newUID, removed, err
}

func (l *Lease) DeleteDraft(ctx context.Context, uid uint32) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.DeleteDraft(ctx, uid) })
}

func (l *Lease) SaveSentCopy(ctx context.Context, raw []byte) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.SaveSentCopy(ctx, raw) })
}

func (l *Lease) ServerFilesSentMail(ctx context.Context) (bool, error) {
	c, err := l.begin(ctx)
	if err != nil {
		return false, err
	}
	// Answered from what the session already knows: no server outcome.
	defer c.cancel(nil)
	defer c.stop()
	return c.s.ServerFilesSentMail(c.ctx)
}

func (l *Lease) FetchRaw(ctx context.Context, folder string, uid, uidValidity uint32) ([]byte, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) ([]byte, error) {
		return s.FetchRaw(ctx, folder, uid, uidValidity)
	})
}

func (l *Lease) FindFolder(ctx context.Context, name string) (string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (string, error) { return s.FindFolder(ctx, name) })
}

func (l *Lease) EnsureFolder(ctx context.Context, name string) (string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (string, error) { return s.EnsureFolder(ctx, name) })
}

func (l *Lease) AppendTo(ctx context.Context, folder string, flags []string, raw []byte) (uint32, uint32, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) (uint32, uint32, error) {
		return s.AppendTo(ctx, folder, flags, raw)
	})
}

func (l *Lease) MoveToDrafts(ctx context.Context, folder string, uid, uidValidity uint32) (uint32, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (uint32, error) {
		return s.MoveToDrafts(ctx, folder, uid, uidValidity)
	})
}

func (l *Lease) DeleteUID(ctx context.Context, folder string, uid, uidValidity uint32) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.DeleteUID(ctx, folder, uid, uidValidity) })
}

// bulkError answers every target of a bulk call with err.
func bulkError(targets []imap.BulkTarget, err error) []imap.BulkResult {
	out := make([]imap.BulkResult, len(targets))
	for i, t := range targets {
		out[i] = imap.BulkResult{Folder: t.Folder, UID: t.UID, Err: err}
	}
	return out
}

func (l *Lease) FetchPreviews(ctx context.Context, folder string, uids []uint32) (map[uint32]string, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (map[uint32]string, error) {
		return s.FetchPreviews(ctx, folder, uids)
	})
}

// FolderStatus is Session.FolderStatus: a folder's message and unseen
// counts (the live-update inbox poller).
func (l *Lease) FolderStatus(ctx context.Context, folder string) (messages, unseen uint32, err error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) (uint32, uint32, error) {
		return s.FolderStatus(ctx, folder)
	})
}

// FolderCounts is Session.FolderCounts: one STATUS with the counts and
// UIDNEXT that tell a notifier mail arrived.
func (l *Lease) FolderCounts(ctx context.Context, folder string) (imap.FolderCounts, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.FolderCounts, error) {
		return s.FolderCounts(ctx, folder)
	})
}

// NewArrivals is Session.NewArrivals: the messages from fromUID up, as a
// notification names them.
func (l *Lease) NewArrivals(ctx context.Context, folder string, uidValidity, fromUID uint32, counts func(imap.Arrival) bool, keep int) (imap.Arrivals, error) {
	return do(l, ctx, func(s *imap.Session, ctx context.Context) (imap.Arrivals, error) {
		return s.NewArrivals(ctx, folder, uidValidity, fromUID, counts, keep)
	})
}

func (l *Lease) MetadataAvailable(ctx context.Context) (bool, error) {
	c, err := l.begin(ctx)
	if err != nil {
		return false, err
	}
	// Answered from what the session already knows: no server outcome.
	defer c.cancel(nil)
	defer c.stop()
	return c.s.MetadataAvailable(c.ctx)
}

func (l *Lease) GetMetadata(ctx context.Context, entry string) ([]byte, bool, error) {
	return do2(l, ctx, func(s *imap.Session, ctx context.Context) ([]byte, bool, error) {
		return s.GetMetadata(ctx, entry)
	})
}

func (l *Lease) SetMetadata(ctx context.Context, entry string, value []byte) error {
	return l.run(ctx, func(s *imap.Session, ctx context.Context) error { return s.SetMetadata(ctx, entry, value) })
}
