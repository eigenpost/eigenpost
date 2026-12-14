package schedule

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// fakeQueue is mox's queue for alice's account: each list gives the next
// of lists (the last one again once they run out).
type fakeQueue struct {
	mu        sync.Mutex
	lists     [][]identity.Queued
	listErr   error
	actErr    error
	listed    int
	cancelled []int64
	released  []int64
}

func (q *fakeQueue) ListScheduled(ctx context.Context, userID, accountID string) ([]identity.Queued, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.listed++
	if q.listErr != nil {
		return nil, q.listErr
	}
	if len(q.lists) == 0 {
		return nil, nil
	}
	l := q.lists[0]
	if len(q.lists) > 1 {
		q.lists = q.lists[1:]
	}
	return l, nil
}

func (q *fakeQueue) CancelScheduled(ctx context.Context, userID, accountID string, id int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.actErr != nil {
		return q.actErr
	}
	q.cancelled = append(q.cancelled, id)
	return nil
}

func (q *fakeQueue) ReleaseScheduled(ctx context.Context, userID, accountID string, id int64) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.actErr != nil {
		return q.actErr
	}
	q.released = append(q.released, id)
	return nil
}

func (q *fakeQueue) listCount() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.listed
}

// heldScheduler is h's scheduler with the held path; onMox answers for
// every account.
func (h *harness) heldScheduler(t *testing.T, q *fakeQueue, onMox bool) *Scheduler {
	t.Helper()
	s := h.scheduler(t)
	WithHold(q, func(context.Context, string, string) (bool, error) { return onMox, nil })(s)
	return s
}

// held stores a message in Scheduled and its held row.
func (h *harness) held(t *testing.T, uid uint32, sendAt time.Time, queueID int64, origin *Origin) Scheduled {
	row := h.schedule(uid, sendAt, origin)
	t.Helper()
	h.rows.edit(t, row.ID, func(r *Scheduled) { r.State, r.QueueID = StateHeld, queueID })
	row.State, row.QueueID = StateHeld, queueID
	return row
}

var sendAtHeld = t0.Add(24 * time.Hour)

func TestHold_SubmitsWithHoldUntil(t *testing.T) {
	h := newHarness()
	q := &fakeQueue{lists: [][]identity.Queued{
		{{ID: 40, SendAt: sendAtHeld, Recipients: 1, MessageID: "<m0@example.com>"}},
		{{ID: 40, SendAt: sendAtHeld, Recipients: 1, MessageID: "<m0@example.com>"}, {ID: 41, SendAt: sendAtHeld, Recipients: 2, MessageID: "<m1@example.com>"}},
	}}
	s := h.heldScheduler(t, q, true)

	id, err := s.Hold(context.Background(), "alice", "acct-1", smtp.SMTPConfig{}, storedMessage("m1"), sendAtHeld)
	if err != nil || id != 41 {
		t.Fatalf("Hold = %d, %v; want 41", id, err)
	}
	sent := h.relay.all()
	if len(sent) != 1 || !sent[0].holdUntil.Equal(sendAtHeld) {
		t.Fatalf("relayed %+v, want one held until %v", sent, sendAtHeld)
	}
	m := sent[0]
	if !slices.Equal(m.rcpts, []string{"bob@example.org", "carol@example.net"}) || bytes.Contains(m.raw, []byte("carol@example.net")) {
		t.Errorf("envelope to %v, bytes:\n%s", m.rcpts, m.raw)
	}
	if !bytes.Contains(m.raw, []byte("Date: "+sendAtHeld.Format(dateLayout))) {
		t.Errorf("Date not the send time:\n%s", m.raw)
	}
}

func TestHold_NotHeld(t *testing.T) {
	for _, tc := range []struct {
		name     string
		queue    *fakeQueue
		onMox    bool
		relayErr error
		relayed  int
	}{
		{name: "no queue"},
		{name: "not on mox", queue: &fakeQueue{}},
		{name: "queue can't be asked", queue: &fakeQueue{listErr: identity.ErrUnavailable}, onMox: true},
		{name: "no FUTURERELEASE", queue: &fakeQueue{}, onMox: true, relayErr: smtp.ErrHoldUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness()
			h.relay.err = tc.relayErr
			s := h.scheduler(t)
			if tc.queue != nil {
				s = h.heldScheduler(t, tc.queue, tc.onMox)
			}
			_, err := s.Hold(context.Background(), "alice", "acct-1", smtp.SMTPConfig{}, storedMessage("m1"), sendAtHeld)
			if !errors.Is(err, ErrNotHeld) {
				t.Fatalf("err = %v, want ErrNotHeld", err)
			}
			if n := len(h.relay.all()); n != 0 {
				t.Errorf("%d messages relayed, want none", n)
			}
		})
	}
}

func TestHold_SubmissionRefused(t *testing.T) {
	h := newHarness()
	h.relay.err = &smtp.SendRejected{Err: errors.New("550 no")}
	s := h.heldScheduler(t, &fakeQueue{}, true)
	_, err := s.Hold(context.Background(), "alice", "acct-1", smtp.SMTPConfig{}, storedMessage("m1"), sendAtHeld)
	var rejected *smtp.SendRejected
	if !errors.As(err, &rejected) {
		t.Fatalf("err = %v, want the submission's", err)
	}
}

func TestHold_NotListed(t *testing.T) {
	for name, after := range map[string][]identity.Queued{
		"none":          nil,
		"another":       {{ID: 41, SendAt: sendAtHeld, MessageID: "<m0@example.com>"}},
		"no message id": {{ID: 41, SendAt: sendAtHeld}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness()
			s := h.heldScheduler(t, &fakeQueue{lists: [][]identity.Queued{nil, after}}, true)
			_, err := s.Hold(context.Background(), "alice", "acct-1", smtp.SMTPConfig{}, storedMessage("m1"), sendAtHeld)
			if !errors.Is(err, ErrNotQueued) {
				t.Fatalf("err = %v, want ErrNotQueued", err)
			}
		})
	}
}

func TestTakeBack(t *testing.T) {
	for _, tc := range []struct {
		name    string
		queueID int64
		actErr  error
		want    error
	}{
		{name: "taken back", queueID: 41},
		{name: "sending", queueID: 41, actErr: identity.ErrSending, want: ErrAlreadySending},
		{name: "gone", queueID: 41, actErr: identity.ErrNotFound, want: ErrAlreadySending},
		{name: "id unknown", want: ErrAlreadySending},
		{name: "unavailable", queueID: 41, actErr: identity.ErrUnavailable, want: identity.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness()
			q := &fakeQueue{actErr: tc.actErr}
			s := h.heldScheduler(t, q, true)
			row := h.held(t, 1, sendAtHeld, tc.queueID, nil)
			err := s.TakeBack(context.Background(), row)
			if !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want == nil && !slices.Equal(q.cancelled, []int64{41}) {
				t.Errorf("cancelled %v, want 41", q.cancelled)
			}
		})
	}
}

func TestSendNow_ReleasesHeld(t *testing.T) {
	h := newHarness()
	q := &fakeQueue{}
	s := h.heldScheduler(t, q, true)
	row := h.held(t, 1, sendAtHeld, 41, nil)

	if err := s.SendNow(context.Background(), "acct-1", 1); err != nil {
		t.Fatalf("SendNow: %v", err)
	}
	s.sendsGroup.Wait()
	if !slices.Equal(q.released, []int64{41}) || len(h.relay.all()) != 0 {
		t.Errorf("released %v, relayed %d; want 41 released by mox only", q.released, len(h.relay.all()))
	}
	if r, _ := h.rows.get(row.ID); r.State != StateHeld || !r.NextAttemptAt.Equal(t0) {
		t.Errorf("row = %+v, want held and due now", r)
	}

	q.actErr = identity.ErrNotFound
	if err := s.SendNow(context.Background(), "acct-1", 1); !errors.Is(err, ErrBusy) {
		t.Errorf("gone from mox: err = %v, want ErrBusy", err)
	}
}

func TestSendNow_WaitingRowAsBefore(t *testing.T) {
	h := newHarness()
	s := h.heldScheduler(t, &fakeQueue{}, true)
	h.schedule(1, t0.Add(time.Hour), nil)
	if err := s.SendNow(context.Background(), "acct-1", 1); err != nil {
		t.Fatalf("SendNow: %v", err)
	}
	s.sendsGroup.Wait()
	if len(h.relay.all()) != 1 {
		t.Errorf("relayed %d, want the webmail's own send", len(h.relay.all()))
	}
}

func TestTidyHeld(t *testing.T) {
	origin := &Origin{Folder: "INBOX", UID: 42, UIDValidity: 7, Kind: OriginReply}
	h := newHarness()
	q := &fakeQueue{lists: [][]identity.Queued{{
		{ID: 41, SendAt: t0, Sending: true},
		{ID: 42, SendAt: t0},
	}}}
	s := h.heldScheduler(t, q, true)
	sending := h.held(t, 1, t0.Add(-time.Minute), 41, origin)
	gone := h.held(t, 2, t0.Add(-time.Minute), 40, nil)
	still := h.held(t, 3, t0.Add(-time.Minute), 42, nil)
	notDue := h.held(t, 4, t0.Add(time.Hour), 43, nil)

	run(s)

	for _, row := range []Scheduled{sending, gone} {
		if r, ok := h.rows.get(row.ID); ok {
			t.Errorf("row %d = %+v, want removed once sent", row.UID, r)
		}
	}
	for _, row := range []Scheduled{still, notDue} {
		if r, ok := h.rows.get(row.ID); !ok || r.State != StateHeld {
			t.Errorf("row %d = %+v, want still held", row.UID, r)
		}
	}
	if len(h.relay.all()) != 0 {
		t.Errorf("the webmail relayed %d messages; mox sends held ones", len(h.relay.all()))
	}
	h.server.mu.Lock()
	defer h.server.mu.Unlock()
	if len(h.server.sentCopies) != 2 || !bytes.Contains(h.server.sentCopies[0], []byte("carol@example.net")) {
		t.Errorf("%d Sent copies, want 2 with Bcc kept", len(h.server.sentCopies))
	}
	if !slices.Equal(h.server.flagged, []string{`INBOX/42/7 \Answered`}) {
		t.Errorf("flags set %v, want \\Answered on INBOX 42", h.server.flagged)
	}
	slices.Sort(h.server.deleted)
	if !slices.Equal(h.server.deleted, []uint32{1, 2}) {
		t.Errorf("deleted %v from Scheduled, want 1 and 2", h.server.deleted)
	}
	if q.listCount() != 1 {
		t.Errorf("asked mox %d times, want once for the account", q.listCount())
	}
}

func TestTidyHeld_QueueUnreachableWaits(t *testing.T) {
	h := newHarness()
	s := h.heldScheduler(t, &fakeQueue{listErr: identity.ErrUnavailable}, true)
	row := h.held(t, 1, t0.Add(-time.Minute), 41, nil)
	run(s)
	if r, ok := h.rows.get(row.ID); !ok || r.State != StateHeld {
		t.Errorf("row = %+v, want still held", r)
	}
}

func TestHoldWaiting_HandsOverFutureRows(t *testing.T) {
	h := newHarness()
	later, far := t0.Add(time.Hour), t0.Add(200*24*time.Hour)
	a := h.schedule(1, later, nil)
	b := h.schedule(2, far, nil)
	soon := h.schedule(3, t0.Add(time.Minute), nil)
	q := &fakeQueue{lists: [][]identity.Queued{
		nil,
		{{ID: 50, MessageID: "<m1@example.com>"}},
		{{ID: 50, MessageID: "<m1@example.com>"}},
		{{ID: 50, MessageID: "<m1@example.com>"}, {ID: 51, MessageID: "<m2@example.com>"}},
	}}
	s := h.heldScheduler(t, q, true)

	n, err := s.HoldWaiting(context.Background(), "alice", "acct-1")
	if err != nil || n != 2 {
		t.Fatalf("HoldWaiting = %d, %v; want 2", n, err)
	}
	for _, tc := range []struct {
		row   Scheduled
		state State
		qid   int64
	}{{a, StateHeld, 50}, {b, StateHeld, 51}, {soon, StateWaiting, 0}} {
		got, _ := h.rows.get(tc.row.ID)
		if got.State != tc.state || got.QueueID != tc.qid {
			t.Errorf("uid %d: %s/%d, want %s/%d", got.UID, got.State, got.QueueID, tc.state, tc.qid)
		}
	}
	sent := h.relay.all()
	if len(sent) != 2 || !sent[0].holdUntil.Equal(later) || !sent[1].holdUntil.Equal(far) {
		t.Fatalf("relayed %+v", sent)
	}

	// A second pass finds nothing left to hand over.
	if n, err := s.HoldWaiting(context.Background(), "alice", "acct-1"); err != nil || n != 0 {
		t.Fatalf("second HoldWaiting = %d, %v; want 0", n, err)
	}
}

func TestHoldWaiting_NotHeldStaysWaiting(t *testing.T) {
	h := newHarness()
	row := h.schedule(1, t0.Add(time.Hour), nil)
	s := h.heldScheduler(t, &fakeQueue{listErr: identity.ErrUnavailable}, true)

	n, err := s.HoldWaiting(context.Background(), "alice", "acct-1")
	if !errors.Is(err, ErrNotHeld) || n != 0 {
		t.Fatalf("HoldWaiting = %d, %v; want ErrNotHeld", n, err)
	}
	got, _ := h.rows.get(row.ID)
	if got.State != StateWaiting || !got.NextAttemptAt.Equal(row.NextAttemptAt) {
		t.Fatalf("row %s due %v, want waiting due %v", got.State, got.NextAttemptAt, row.NextAttemptAt)
	}
	if n := len(h.relay.all()); n != 0 {
		t.Fatalf("relayed %d", n)
	}
}

func TestHoldWaiting_NotOnMox(t *testing.T) {
	h := newHarness()
	row := h.schedule(1, t0.Add(time.Hour), nil)
	s := h.heldScheduler(t, &fakeQueue{}, false)
	if n, err := s.HoldWaiting(context.Background(), "alice", "acct-1"); err != nil || n != 0 {
		t.Fatalf("HoldWaiting = %d, %v; want 0, nil", n, err)
	}
	if got, _ := h.rows.get(row.ID); got.State != StateWaiting {
		t.Fatalf("row %s, want waiting", got.State)
	}
}
