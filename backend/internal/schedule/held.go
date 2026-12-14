package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/eigenpost/webmail/backend/internal/identity"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// On the bundled mox a scheduled message is handed to mox when it is
// stored, held in its queue until its time (MAIL FROM HOLDUNTIL), so it goes
// out with Eigenpost stopped. Its row stays, held, so it can be taken back
// or released; once mox has sent it, the scheduler saves the Sent copy,
// marks the original and removes the Scheduled copy, as after its own sends.

var (
	// ErrNotHeld is an account whose server won't hold the message: it isn't
	// on the bundled mox, or mox can't be asked or offers no FUTURERELEASE.
	// Nothing was sent; the message is scheduled as on any other server.
	ErrNotHeld = errors.New("schedule: the mail server won't hold the message")
	// ErrAlreadySending is a held message mox can no longer give back: a
	// recipient was tried, or it has gone.
	ErrAlreadySending = errors.New("schedule: the mail server is already sending it")
	// ErrNotQueued is a message mox took to hold whose entry in its queue
	// can't be found.
	ErrNotQueued = errors.New("schedule: the mail server took the message, but doesn't list it")
)

// Queue is an account's messages held in the bundled mox's queue;
// *identity.Tokens is the real one.
type Queue interface {
	ListScheduled(ctx context.Context, userID, accountID string) ([]identity.Queued, error)
	CancelScheduled(ctx context.Context, userID, accountID string, id int64) error
	ReleaseScheduled(ctx context.Context, userID, accountID string, id int64) error
}

// Option changes a Scheduler.
type Option func(*Scheduler)

// WithHold hands the messages of accounts onMox names to mox's queue.
// onMox reports whether an account is on the bundled mox and signs in with
// tokens.
func WithHold(queue Queue, onMox func(ctx context.Context, userID, accountID string) (bool, error)) Option {
	return func(s *Scheduler) {
		s.queue, s.onMox = queue, onMox
	}
}

// Hold submits raw, a message just stored in Scheduled, for mox to hold
// until sendAt, and returns mox's id of it. ErrNotHeld when the account's
// server won't hold it, with nothing sent. ErrNotQueued when mox took it but
// its entry can't be found, so it can't be taken back. Any other error is
// the submission's, as SendRaw has them.
func (s *Scheduler) Hold(ctx context.Context, userID, accountID string, cfg smtp.SMTPConfig, raw []byte, sendAt time.Time) (int64, error) {
	if s.queue == nil {
		return 0, ErrNotHeld
	}
	onMox, err := s.onMox(ctx, userID, accountID)
	if err != nil {
		return 0, err
	}
	if !onMox {
		return 0, ErrNotHeld
	}
	log := s.logger.With("accountId", accountID)
	from, rcpts, out, err := envelope(raw, sendAt)
	if err != nil {
		return 0, err
	}
	messageID, err := MessageID(raw)
	if err != nil {
		return 0, err
	}
	// Upstream mox offers FUTURERELEASE too, without the calls to take a
	// message back: asked first, so a mox without them is never handed one.
	if _, err := s.queue.ListScheduled(ctx, userID, accountID); err != nil {
		log.Info("schedule: mox's queue can't be asked; the webmail sends it", "error", err)
		return 0, ErrNotHeld
	}
	if err := s.relay.SendRaw(ctx, cfg, from, rcpts, out, sendAt); err != nil {
		if errors.Is(err, smtp.ErrHoldUnsupported) {
			log.Info("schedule: the server offers no FUTURERELEASE; the webmail sends it")
			return 0, ErrNotHeld
		}
		return 0, err
	}
	// Mox's answer to the submission names no id: its entry is found by
	// the Message-ID.
	listed, err := s.queue.ListScheduled(ctx, userID, accountID)
	if err != nil {
		log.Error("schedule: held by mox, but its queue can't be asked; it can't be taken back", "error", err)
		return 0, fmt.Errorf("%w: %w", ErrNotQueued, err)
	}
	for _, q := range listed {
		if sameMessageID(q.MessageID, messageID) {
			return q.ID, nil
		}
	}
	log.Error("schedule: held by mox, but its queue doesn't list it; it can't be taken back")
	return 0, ErrNotQueued
}

// sameMessageID compares two Message-IDs, each with or without its <>.
func sameMessageID(a, b string) bool {
	trim := func(s string) string { return strings.Trim(strings.TrimSpace(s), "<>") }
	return trim(a) != "" && trim(a) == trim(b)
}

// TakeBack takes a held message back from mox's queue, before it is moved
// to Drafts. ErrAlreadySending when mox can't give it back.
func (s *Scheduler) TakeBack(ctx context.Context, row Scheduled) error {
	if s.queue == nil || row.QueueID == 0 {
		return ErrAlreadySending
	}
	err := s.queue.CancelScheduled(ctx, row.UserID, row.AccountID, row.QueueID)
	if errors.Is(err, identity.ErrSending) || errors.Is(err, identity.ErrNotFound) {
		return ErrAlreadySending
	}
	return err
}

// release has mox send a held message now, and makes its row due so the
// scheduler tidies up after it without waiting for its time.
func (s *Scheduler) release(ctx context.Context, row Scheduled) error {
	if row.QueueID == 0 {
		return ErrBusy
	}
	err := s.queue.ReleaseScheduled(ctx, row.UserID, row.AccountID, row.QueueID)
	if errors.Is(err, identity.ErrNotFound) {
		return ErrBusy
	}
	if err != nil {
		return err
	}
	if err := s.rows.Release(ctx, row.ID, s.now()); err != nil && !errors.Is(err, ErrNotFound) {
		s.logger.Warn("schedule: released, but its row wasn't; it's tidied up at its time", "scheduleId", row.ID, "accountId", row.AccountID, "error", err)
	}
	return nil
}

// tidyHeld asks mox about the held rows past their time and tidies up after
// the ones it has sent: gone from its queue, or tried.
func (s *Scheduler) tidyHeld(ctx context.Context) {
	if s.queue == nil {
		return
	}
	storeCtx, cancel := context.WithTimeout(ctx, storeTimeout)
	due, err := s.rows.DueHeld(storeCtx, s.now(), maxInFlight)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Warn("schedule: reading held messages failed", "error", err)
		}
		return
	}
	type account struct{ userID, accountID string }
	var order []account
	byAccount := map[account][]Scheduled{}
	for _, row := range due {
		a := account{row.UserID, row.AccountID}
		if _, ok := byAccount[a]; !ok {
			order = append(order, a)
		}
		byAccount[a] = append(byAccount[a], row)
	}
	for _, a := range order {
		listCtx, cancel := context.WithTimeout(ctx, storeTimeout)
		listed, err := s.queue.ListScheduled(listCtx, a.userID, a.accountID)
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				s.logger.Info("schedule: mox's queue can't be asked; asking again later", "accountId", a.accountID, "error", err)
			}
			continue
		}
		for _, row := range byAccount[a] {
			if stillHeld(listed, row.QueueID) {
				continue
			}
			sendCtx, ok := s.begin()
			if !ok {
				return
			}
			go func() {
				defer s.sendsGroup.Done()
				s.tidy(sendCtx, row)
			}()
		}
	}
}

// stillHeld reports whether mox lists id untried. A row whose id was never
// learned can't be asked about; past its time, it is taken as sent.
func stillHeld(listed []identity.Queued, id int64) bool {
	for _, q := range listed {
		if q.ID == id && id != 0 {
			return !q.Sending
		}
	}
	return false
}

// tidy does what follows a send for a held row mox has sent.
func (s *Scheduler) tidy(ctx context.Context, row Scheduled) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	log := s.logger.With("scheduleId", row.ID, "accountId", row.AccountID)

	mailbox, err := s.accounts.Mailbox(ctx, row.UserID, row.AccountID)
	if err != nil {
		log.Info("schedule: sent by mox; tidying up later", "error", err)
		return
	}
	defer closeMailbox(ctx, log, mailbox)
	raw, err := mailbox.FetchRaw(ctx, row.Folder, row.UID, row.UIDValidity)
	gone := err != nil && isGone(err)
	if err != nil && !gone {
		log.Info("schedule: sent by mox; tidying up later", "error", err)
		return
	}

	storeCtx, storeCancel := context.WithTimeout(ctx, storeTimeout)
	err = s.rows.MarkHeldSent(storeCtx, row.ID)
	storeCancel()
	if errors.Is(err, ErrNotFound) {
		// Cancelled meanwhile, or another scheduler took it.
		return
	}
	if err != nil {
		log.Error("schedule: sent by mox, but recording it failed", "error", err)
		return
	}
	log.Info("schedule: sent by mox")
	if gone {
		s.deleteRow(ctx, log, row)
		return
	}
	// Mox sent it with the Date it was handed with, its send time.
	s.afterSend(ctx, log, row, mailbox, raw, row.SendAt)
}

// holdAhead is how soon a waiting message may be due and still be handed to
// mox by HoldWaiting; one due sooner is left to the scheduler's next pass.
const holdAhead = 2 * time.Minute

// HoldWaiting hands accountID's waiting messages, scheduled before mox could
// hold them, to mox as Hold does, and turns their rows held. It returns how
// many mox now holds. A message it can't hand over stays waiting, with the
// rest after it, for the scheduler to send at its time and a later call to
// try again (ErrNotHeld when mox won't hold it). Nothing changes for an
// account that isn't on the bundled mox.
func (s *Scheduler) HoldWaiting(ctx context.Context, userID, accountID string) (int, error) {
	if s.queue == nil {
		return 0, nil
	}
	onMox, err := s.onMox(ctx, userID, accountID)
	if err != nil || !onMox {
		return 0, err
	}
	now := s.now()
	rows, err := s.rows.ClaimToHold(ctx, accountID, now.Add(holdAhead), now)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	log := s.logger.With("accountId", accountID)
	cfg, err := s.accounts.Outgoing(ctx, userID, accountID)
	if err != nil {
		s.unclaim(log, rows...)
		return 0, err
	}
	mailbox, err := s.accounts.Mailbox(ctx, userID, accountID)
	if err != nil {
		s.unclaim(log, rows...)
		return 0, err
	}
	defer closeMailbox(ctx, log, mailbox)
	held := 0
	for i, row := range rows {
		if err := s.holdClaimed(ctx, log, mailbox, cfg, row); err != nil {
			// The account's server failing one message fails the rest.
			s.unclaim(log, rows[i:]...)
			return held, err
		}
		held++
	}
	return held, nil
}

// holdClaimed hands one claimed row's message to mox and records it held.
// On error the row is still claimed.
func (s *Scheduler) holdClaimed(ctx context.Context, log *slog.Logger, mailbox Mailbox, cfg smtp.SMTPConfig, row Scheduled) error {
	raw, err := mailbox.FetchRaw(ctx, row.Folder, row.UID, row.UIDValidity)
	if err != nil {
		return err
	}
	queueID, err := s.Hold(ctx, row.UserID, row.AccountID, cfg, raw, row.SendAt)
	if err != nil && !errors.Is(err, ErrNotQueued) {
		return err
	}
	// Without its id (ErrNotQueued) mox still holds it: it is tidied up as
	// sent once due, as when scheduled.
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), storeTimeout)
	defer cancel()
	if err := s.rows.MarkHeld(storeCtx, row.ID, queueID); err != nil {
		row.QueueID = queueID
		if tbErr := s.TakeBack(storeCtx, row); tbErr != nil {
			log.Error("schedule: held by mox, but not recorded; it may go twice", "scheduleId", row.ID, "error", tbErr)
		}
		return err
	}
	return nil
}

// unclaim puts rows claimed to hold back to waiting, due as before.
func (s *Scheduler) unclaim(log *slog.Logger, rows ...Scheduled) {
	ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
	defer cancel()
	for _, row := range rows {
		if err := s.rows.Retry(ctx, row.ID, row.NextAttemptAt, row.Attempts); err != nil {
			log.Error("schedule: putting back a message not handed to mox failed; it will show as interrupted", "scheduleId", row.ID, "error", err)
		}
	}
}
