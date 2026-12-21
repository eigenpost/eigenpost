//go:build integration

package webmailapp

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/contacts"
	"github.com/eigenpost/eigenpost/core/server/imap/pool"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
	"github.com/eigenpost/eigenpost/core/server/smtp"
	"github.com/eigenpost/eigenpost/webmail/server/datamove"
	"github.com/eigenpost/eigenpost/webmail/server/schedule"
	"github.com/eigenpost/eigenpost/webmail/server/webmailapi"
)

// The move of the data the webmail kept to the test network's mox, as main
// wires it, over a mailbox signed in with tokens and a database of its own
// (a schema of its own): its trusted senders, its contacts and two waiting
// messages, one 200 days ahead.

func TestDataMove_Integration(t *testing.T) {
	r := newIdentityRig(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	login, account := r.login(t, r.service(true), r.password)
	userID := login.Session.UserID

	imapPool := pool.New(pool.Config{Logger: quietLog})
	t.Cleanup(func() {
		if err := imapPool.Close(context.Background()); err != nil {
			t.Logf("close the pool: %v", err)
		}
	})
	openUserMail := func(ctx context.Context, userID, accountID string) (userMail, error) {
		account, err := r.store.GetMailAccount(ctx, userID, accountID)
		if err != nil {
			return nil, err
		}
		cfg, err := imapSessionConfig(r.creds, r.dialFor, account)
		if err != nil {
			return nil, err
		}
		return imapPool.Lease(ctx, userID, cfg)
	}
	moves := datamove.NewStore(r.pool)
	trusted := webmailapi.NewMailServerTrustedSenders(r.store, trustedSendersOnServer(r.store, r.creds, openUserMail), moves)
	rows := schedule.NewStore(r.pool)
	scheduler := schedule.New(rows,
		scheduleAccounts{getAccount: r.store.GetMailAccount, creds: r.creds, dialFor: r.dialFor, pool: imapPool},
		&smtp.Client{Logger: quietLog}, nil, quietLog,
		schedule.WithHold(r.tokens, func(ctx context.Context, userID, accountID string) (bool, error) {
			account, err := r.store.GetMailAccount(ctx, userID, accountID)
			if err != nil {
				return false, err
			}
			return r.creds.SignsInWithTokens(account), nil
		}))
	job := datamove.New(moves, scheduler, trusted, newMoxContacts(r.cfg, r.store, r.creds, r.pool, moves), quietLog)

	// Trusted senders in the database, one already on mox.
	senders := []string{"bob@example.com", "carol@example.org", "dave@example.net"}
	for _, a := range senders {
		if err := r.store.AddTrustedSender(ctx, userID, a); err != nil {
			t.Fatal(err)
		}
	}
	session, err := r.connectIMAP(t, ctx, account)
	if err != nil {
		t.Fatal(err)
	}
	if err := session.SetMetadata(ctx, webmailapi.TrustedSendersEntry, []byte("bob@example.com\nerin@example.org")); err != nil {
		t.Fatal(err)
	}

	// Contacts in the database, and one already on mox, when it offers CardDAV.
	for _, c := range []contacts.Contact{
		contacts.New("Bob", []string{"bob@example.com"}, ""),
		contacts.New("Carol", []string{"carol@example.org"}, "met at the fair"),
	} {
		if _, err := contacts.NewPostgresBook(r.pool, userID).Save(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	book, noCardDAV := r.moxBook(ctx, account)
	if noCardDAV == nil {
		if added, err := book.Add(ctx, contacts.New("Erin", []string{"erin@example.org"}, "")); err != nil || !added {
			t.Fatalf("add Erin on mox: %v, %v", added, err)
		}
	}

	// Two waiting messages, when this mox can hold them.
	holds, why := holdsAYearAhead(t, ctx, r, userID, account.ID)
	var waiting []schedule.Scheduled
	if holds {
		folder, err := session.EnsureFolder(ctx, "Scheduled")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		for i, sendAt := range []time.Time{now.Add(time.Hour), now.Add(200 * 24 * time.Hour)} {
			raw := fmt.Sprintf("From: %[1]s\r\nTo: %[1]s\r\nSubject: Later %[2]d\r\nDate: %[3]s\r\nMessage-Id: <%[4]s@example.org>\r\n\r\nHello\r\n",
				r.address, i, now.Format(time.RFC1123Z), moxtest.Unique("move"))
			validity, uid, err := session.AppendTo(ctx, folder, []string{`\Seen`}, []byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			row, err := rows.Insert(ctx, schedule.Scheduled{UserID: userID, AccountID: account.ID, Folder: folder, UIDValidity: validity, UID: uid, SendAt: sendAt})
			if err != nil {
				t.Fatal(err)
			}
			waiting = append(waiting, row)
		}
		// Nothing is left in mox's queue to go out later.
		t.Cleanup(func() {
			for _, row := range waiting {
				got, err := rows.GetByUID(context.Background(), row.AccountID, row.UID)
				if err == nil && got.QueueID != 0 {
					if err := r.tokens.CancelScheduled(context.Background(), userID, account.ID, got.QueueID); err != nil {
						t.Logf("take back %d: %v", got.QueueID, err)
					}
				}
			}
		})
	}

	people, err := moves.People(ctx)
	if err != nil || !slices.Contains(people, userID) {
		t.Fatalf("People = %v, %v; want the mailbox's user", people, err)
	}

	type outcome struct {
		entry  string
		count  int
		states string
		queued int
		cards  int // contacts on mox
		moved  int // contacts recorded moved
	}
	look := func() outcome {
		t.Helper()
		var o outcome
		value, _, err := session.GetMetadata(ctx, webmailapi.TrustedSendersEntry)
		if err != nil {
			t.Fatal(err)
		}
		o.entry = string(value)
		if err := r.pool.QueryRow(ctx, `SELECT count FROM data_moves WHERE user_id = $1 AND kind = $2`, userID, datamove.TrustedSenders).Scan(&o.count); err != nil {
			t.Fatalf("the trusted senders' move isn't recorded: %v", err)
		}
		var states []string
		for _, row := range waiting {
			got, err := rows.GetByUID(ctx, row.AccountID, row.UID)
			if err != nil {
				t.Fatal(err)
			}
			states = append(states, string(got.State)+"/"+strconv.FormatInt(got.QueueID, 10))
		}
		o.states = strings.Join(states, ",")
		if noCardDAV == nil {
			list, err := book.List(ctx)
			if err != nil {
				t.Fatal(err)
			}
			o.cards = len(list)
			if err := r.pool.QueryRow(ctx, `SELECT COALESCE((SELECT count FROM data_moves WHERE user_id = $1 AND kind = $2), -1)`, userID, datamove.Contacts).Scan(&o.moved); err != nil {
				t.Fatal(err)
			}
		}
		if holds {
			queued, err := r.tokens.ListScheduled(ctx, userID, account.ID)
			if err != nil {
				t.Fatal(err)
			}
			o.queued = len(queued)
		}
		return o
	}

	job.Run(ctx)
	first := look()
	if want := "bob@example.com\ncarol@example.org\ndave@example.net\nerin@example.org"; first.entry != want {
		t.Errorf("entry = %q, want %q", first.entry, want)
	}
	if first.count != len(senders) {
		t.Errorf("moved count = %d, want %d", first.count, len(senders))
	}
	if stored, err := r.store.ListTrustedSenders(ctx, userID); err != nil || len(stored) != len(senders) {
		t.Errorf("the database holds %d trusted senders, %v; want its %d rows kept", len(stored), err, len(senders))
	}

	// A second run changes nothing.
	job.Run(ctx)
	if second := look(); second != first {
		t.Errorf("second run: %+v, first %+v", second, first)
	}
	people, err = moves.People(ctx)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("contacts", func(t *testing.T) {
		if noCardDAV != nil {
			t.Skip("the test mox offers no CardDAV: " + noCardDAV.Error())
		}
		if first.cards != 3 || first.moved != 2 {
			t.Errorf("mox has %d contacts, %d recorded moved; want Bob and Carol added beside Erin, 2 moved", first.cards, first.moved)
		}
		if stored, err := contacts.NewPostgresBook(r.pool, userID).List(ctx); err != nil || len(stored) != 2 {
			t.Errorf("the database holds %d contacts, %v; want its 2 rows kept", len(stored), err)
		}
	})

	t.Run("scheduled", func(t *testing.T) {
		if !holds {
			t.Skip("the test mox can't hold scheduled mail as this needs: " + why)
		}
		for _, s := range strings.Split(first.states, ",") {
			if !strings.HasPrefix(s, "held/") || s == "held/0" {
				t.Errorf("rows %s, want both held with mox's id", first.states)
				break
			}
		}
		if first.queued != len(waiting) {
			t.Errorf("mox holds %d, want %d", first.queued, len(waiting))
		}
		if slices.Contains(people, userID) {
			t.Error("the user is still found with data to move")
		}
	})
}

// moxBook opens account's address book on the test mox with its access token, or says why not:
// a mox before the fork's CardDAV has none.
func (r *identityRig) moxBook(ctx context.Context, account auth.MailAccount) (*contacts.CardDAVBook, error) {
	b, _ := r.cfg.Bundled()
	return contacts.NewCardDAVBookWithToken(ctx, b.ContactsURL, account.IMAPUsername, r.creds.IdentityToken(account, app.IMAPReauth))
}

// holdsAYearAhead reports whether the test mox can hold this account's mail
// as the move needs: it lists the account's scheduled mail, and its
// FUTURERELEASE reaches past 200 days. Else why not.
func holdsAYearAhead(t *testing.T, ctx context.Context, r *identityRig, userID, accountID string) (bool, string) {
	t.Helper()
	if _, err := r.tokens.ListScheduled(ctx, userID, accountID); err != nil {
		return false, "no scheduled/list call (" + err.Error() + ")"
	}
	c, err := (&moxtest.Mox{Host: r.bundled.IMAPHost()}).DialSubmission(ctx)
	if err != nil {
		return false, "submission unreachable (" + err.Error() + ")"
	}
	defer func() {
		if err := c.Close(); err != nil {
			t.Logf("close submission: %v", err)
		}
	}()
	ok, param := c.Extension("FUTURERELEASE")
	if !ok {
		return false, "no FUTURERELEASE"
	}
	fields := strings.Fields(param)
	if len(fields) == 0 {
		return false, "FUTURERELEASE without a maximum"
	}
	maxSeconds, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || time.Duration(maxSeconds)*time.Second < 200*24*time.Hour {
		return false, "FUTURERELEASE holds up to " + fields[0] + " seconds, not 200 days"
	}
	return true, ""
}
