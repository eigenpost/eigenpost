// Package changes tells every process on the database what another one
// changed, over Postgres NOTIFY, so each reads again what it keeps in memory
// and closes the connections it holds. The database announces changes to the
// settings, brands and providers itself (migration 0043); the rest is announced
// with Announce.
package changes

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const channel = "eigenpost_changes"

// What changed. Account, User, Choices and SignedIn name theirs: an id follows.
const (
	Settings  = "settings"
	Brands    = "brands"
	Providers = "providers"
	// Domains are the bundled mail server's.
	Domains = "domains"
	// Account is a mail account whose stored sign-in changed or that is gone,
	// and User a person whose sessions ended.
	Account = "account"
	User    = "user"
	// Choices are a person's preferences and list of accounts, read by their notifications: their
	// id follows.
	Choices = "choices"
	// SignedIn is a person who just signed in on the bundled mail server.
	SignedIn = "signedin"
	// MailKey asks the admin for keys the bundled mail server takes from auth and the webmail.
	MailKey = "mailkey"
	// TokenKey is the key access tokens are checked with.
	TokenKey = "tokenkey"
)

const (
	retryMin = time.Second
	retryMax = time.Minute
	// announceTimeout bounds one announcement, so a slow database doesn't hold
	// up the change it follows.
	announceTimeout = 5 * time.Second
	// handleTimeout bounds one handler, so a stuck one can't hold up the rest
	// for good.
	handleTimeout = 30 * time.Second
)

// Notices announces this process's changes and hears the others'.
type Notices struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	// origin marks this process's own announcements, which it has acted on
	// already and doesn't hear. The database's carry none.
	origin   string
	handlers map[string]func(ctx context.Context, id string) error
}

// New returns the notices of the process using pool.
func New(pool *pgxpool.Pool, logger *slog.Logger) *Notices {
	return &Notices{pool: pool, logger: logger, origin: rand.Text(), handlers: map[string]func(context.Context, string) error{}}
}

// On has f called for each change of topic, with the id it names. What is read
// again as a whole (every topic but those four) is also read each time
// Listen connects, since changes may have been missed before. Call it before
// Listen.
func (n *Notices) On(topic string, f func(ctx context.Context, id string) error) {
	n.handlers[topic] = f
}

// Announce tells the other processes of a change of topic, naming id, "" for
// none. A failure is logged: the change itself is made.
func (n *Notices) Announce(ctx context.Context, topic, id string) {
	if n == nil {
		return
	}
	// The change is made: a caller that has gone doesn't keep it from the others.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), announceTimeout)
	defer cancel()
	if _, err := n.pool.Exec(ctx, `SELECT pg_notify($1, $2)`, channel, strings.Join([]string{topic, id, n.origin}, " ")); err != nil {
		n.logger.ErrorContext(ctx, "could not announce a change to the other services", "topic", topic, "error", err)
	}
}

// Listen hears changes until ctx ends, connecting again when the connection is
// lost.
func (n *Notices) Listen(ctx context.Context) {
	wait := retryMin
	for {
		connected, err := n.listen(ctx)
		if ctx.Err() != nil {
			return
		}
		if connected {
			wait = retryMin
		}
		n.logger.WarnContext(ctx, "not hearing changes other services make; connecting again", "wait", wait.String(), "error", err)
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return
		}
		wait = min(2*wait, retryMax)
	}
}

// listen hears changes on one connection of its own until it fails, and
// reports whether it got to hear any.
func (n *Notices) listen(ctx context.Context) (connected bool, err error) {
	conn, err := pgx.ConnectConfig(ctx, n.pool.Config().ConnConfig.Copy())
	if err != nil {
		return false, err
	}
	defer func() {
		// ctx may have ended; nothing is lost with a listening connection.
		closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if err := conn.Close(closing); err != nil {
			n.logger.DebugContext(ctx, "closing the connection that hears changes failed", "error", err)
		}
	}()
	if _, err := conn.Exec(ctx, "LISTEN "+channel); err != nil {
		return false, fmt.Errorf("listen: %w", err)
	}
	for topic := range n.handlers {
		if topic != Account && topic != User && topic != Choices && topic != SignedIn {
			n.handle(ctx, topic, "")
		}
	}
	for {
		notice, err := conn.WaitForNotification(ctx)
		if err != nil {
			return true, err
		}
		topic, rest, _ := strings.Cut(notice.Payload, " ")
		id, origin, _ := strings.Cut(rest, " ")
		if origin != n.origin {
			n.handle(ctx, topic, id)
		}
	}
}

func (n *Notices) handle(ctx context.Context, topic, id string) {
	f := n.handlers[topic]
	if f == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	if err := f(ctx, id); err != nil && ctx.Err() == nil {
		n.logger.ErrorContext(ctx, "could not take over a change", "topic", topic, "error", err)
	}
}
