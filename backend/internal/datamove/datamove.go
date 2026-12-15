// Package datamove hands a person's data kept by the webmail to the bundled
// mox, which keeps it from then on: their waiting scheduled messages go to
// its queue, held until their time, and their trusted senders into the list
// on their account, and their contacts into their address book there. It runs once for everyone when the server starts, and
// again for a person when they sign in, for those whose tokens couldn't be
// renewed at the start. Nothing is deleted here: the rows stay, unused, for
// the release before this one to read.
//
// Each kind of data is moved for a person by the part that keeps it, which
// knows whether the person's server keeps it (only the bundled mox, signed
// in with tokens) and records it moved; this package only finds who has
// something left and moves them a few at a time.
package datamove

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TrustedSenders is the data_moves kind of trusted senders.
const TrustedSenders = "trusted_senders"

// Contacts is the data_moves kind of contacts.
const Contacts = "contacts"

// atOnce is how many people are moved at the same time.
const atOnce = 4

// Store is the data_moves table, and who still has data to move.
type Store struct {
	pool *pgxpool.Pool
}

// NewStore is the moves in pool.
func NewStore(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

// Moved reports whether userID's data of kind was moved.
func (s *Store) Moved(ctx context.Context, userID, kind string) (bool, error) {
	var moved bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM data_moves WHERE user_id = $1 AND kind = $2)`, userID, kind).Scan(&moved)
	if err != nil {
		return false, fmt.Errorf("datamove: moved: %w", err)
	}
	return moved, nil
}

// RecordMove records userID's data of kind moved, with how many items it
// held. A move already recorded keeps its count.
func (s *Store) RecordMove(ctx context.Context, userID, kind string, count int) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO data_moves (user_id, kind, count) VALUES ($1, $2, $3)
		ON CONFLICT (user_id, kind) DO NOTHING`, userID, kind, count)
	if err != nil {
		return fmt.Errorf("datamove: record: %w", err)
	}
	return nil
}

// People lists the people with something maybe left to move: a waiting
// scheduled message, trusted senders or contacts not yet moved, or cards an
// import holds for their address. Whether their server keeps it is the
// movers' to tell.
func (s *Store) People(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id FROM scheduled_sends WHERE state = 'waiting'
		UNION
		SELECT t.user_id FROM trusted_senders t
		WHERE NOT EXISTS (SELECT 1 FROM data_moves d WHERE d.user_id = t.user_id AND d.kind = $1)
		UNION
		SELECT c.user_id FROM contacts c
		WHERE NOT EXISTS (SELECT 1 FROM data_moves d WHERE d.user_id = c.user_id AND d.kind = $2)
		UNION
		SELECT u.id FROM users u LEFT JOIN mail_accounts p ON p.id = u.primary_account_id
		JOIN import_contacts i ON i.address = lower(COALESCE(u.sign_in_address, p.imap_username))`, TrustedSenders, Contacts)
	if err != nil {
		return nil, fmt.Errorf("datamove: people: %w", err)
	}
	people, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("datamove: people: %w", err)
	}
	return people, nil
}

// WaitingAccounts lists userID's accounts with waiting scheduled messages.
func (s *Store) WaitingAccounts(ctx context.Context, userID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT account_id FROM scheduled_sends WHERE user_id = $1 AND state = 'waiting'`, userID)
	if err != nil {
		return nil, fmt.Errorf("datamove: waiting accounts: %w", err)
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("datamove: waiting accounts: %w", err)
	}
	return accounts, nil
}

// Records is the part of Store the job reads; *Store is the real one.
type Records interface {
	People(ctx context.Context) ([]string, error)
	WaitingAccounts(ctx context.Context, userID string) ([]string, error)
	Moved(ctx context.Context, userID, kind string) (bool, error)
}

// Scheduled hands an account's waiting messages to mox, returning how many
// it holds now; *schedule.Scheduler is the real one.
type Scheduled interface {
	HoldWaiting(ctx context.Context, userID, accountID string) (int, error)
}

// Trusted copies a person's trusted senders to mox and records it, telling
// whether it did now; *api.MailServerTrustedSenders is the real one.
type Trusted interface {
	MoveTrustedSenders(ctx context.Context, userID string) (count int, moved bool, err error)
}

// MovesContacts copies a person's contacts, and cards an import holds for
// them, to mox and records it, telling whether it moved them now; the
// server's moxContacts is the real one.
type MovesContacts interface {
	MoveContacts(ctx context.Context, userID string) (count int, moved bool, err error)
}

// Job moves everyone's data, and a person's again at their sign-in.
type Job struct {
	records   Records
	scheduled Scheduled // nil when scheduled send is off
	trusted   Trusted
	contacts  MovesContacts
	logger    *slog.Logger

	slots chan struct{}

	mu  sync.Mutex
	ctx context.Context // Run's, for the moves at sign-in; nil before Run
}

// New is a job over records; scheduled may be nil.
func New(records Records, scheduled Scheduled, trusted Trusted, contacts MovesContacts, logger *slog.Logger) *Job {
	if logger == nil {
		logger = slog.Default()
	}
	return &Job{records: records, scheduled: scheduled, trusted: trusted, contacts: contacts, logger: logger, slots: make(chan struct{}, atOnce)}
}

// Run moves everyone with something left to move, a few at a time, and
// returns when they are done or ctx ends. From then until ctx ends, a
// sign-in moves the person's data (SignedIn). A restart runs it again:
// what was moved isn't found again.
func (j *Job) Run(ctx context.Context) {
	j.mu.Lock()
	j.ctx = ctx
	j.mu.Unlock()
	var wg sync.WaitGroup
	defer wg.Wait()
	people, err := j.records.People(ctx)
	if err != nil {
		if ctx.Err() == nil {
			j.logger.Error("datamove: finding who has data to move failed", "error", err)
		}
		return
	}
	for _, userID := range people {
		if !j.start(ctx, userID, &wg) {
			return
		}
	}
}

// SignedIn moves userID's data in the background, after a sign-in has
// given them fresh tokens. It returns at once; nothing happens before Run,
// and the move ends with Run's ctx.
func (j *Job) SignedIn(userID string) {
	j.mu.Lock()
	ctx := j.ctx
	j.mu.Unlock()
	if ctx != nil {
		go j.start(ctx, userID, nil)
	}
}

// start waits for a free slot, then moves userID's data in the background,
// counted in wg unless nil; false once ctx ended.
func (j *Job) start(ctx context.Context, userID string, wg *sync.WaitGroup) bool {
	select {
	case j.slots <- struct{}{}:
	case <-ctx.Done():
		return false
	}
	if wg != nil {
		wg.Add(1)
	}
	go func() {
		if wg != nil {
			defer wg.Done()
		}
		defer func() { <-j.slots }()
		j.Move(ctx, userID)
	}()
	return true
}

// Move moves what userID has left, each kind on its own: one failing
// leaves it for the next start or sign-in, and doesn't stop the other.
// One log line per kind moved or failed, naming no address.
func (j *Job) Move(ctx context.Context, userID string) {
	log := j.logger.With("userId", userID)
	if j.scheduled != nil {
		n, err := j.moveScheduled(ctx, userID)
		j.report(ctx, log, "scheduled", n, n > 0, err)
	}
	n, moved, err := j.moveTrusted(ctx, userID)
	j.report(ctx, log, TrustedSenders, n, moved, err)
	n, moved, err = j.contacts.MoveContacts(ctx, userID)
	j.report(ctx, log, Contacts, n, moved, err)
}

func (j *Job) moveScheduled(ctx context.Context, userID string) (int, error) {
	accounts, err := j.records.WaitingAccounts(ctx, userID)
	if err != nil {
		return 0, err
	}
	held := 0
	var errs []error
	for _, accountID := range accounts {
		n, err := j.scheduled.HoldWaiting(ctx, userID, accountID)
		held += n
		errs = append(errs, err)
	}
	return held, errors.Join(errs...)
}

func (j *Job) moveTrusted(ctx context.Context, userID string) (int, bool, error) {
	moved, err := j.records.Moved(ctx, userID, TrustedSenders)
	if err != nil || moved {
		return 0, false, err
	}
	return j.trusted.MoveTrustedSenders(ctx, userID)
}

func (j *Job) report(ctx context.Context, log *slog.Logger, kind string, n int, moved bool, err error) {
	switch {
	case err != nil && ctx.Err() == nil:
		log.Warn("datamove: not moved to the mail server; trying again at the next start or sign-in", "kind", kind, "moved", n, "error", err)
	case moved:
		log.Info("datamove: moved to the mail server", "kind", kind, "count", n)
	}
}
