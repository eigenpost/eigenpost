package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// The bundled server holds a message scheduled for later in its own queue,
// so it goes out at its time with Eigenpost stopped. The service lists the
// account's held messages, takes one back and releases one at once; it names
// the account from the person's own access token, as for app passwords.

// ErrSending is a held message the server has started delivering to at
// least one recipient: it can no longer be taken back.
var ErrSending = errors.New("identity: the message is being sent")

// Queued is one of the account's messages in the server's queue with a later
// send time.
type Queued struct {
	// ID is the server's id of the submission, one for all its recipients.
	ID         int64
	SendAt     time.Time
	Recipients int
	// Sending is set once a recipient was tried; the message then can't be
	// taken back.
	Sending bool
	// MessageID is the message's Message-ID header, with its <>.
	MessageID string
}

type queuedAnswer struct {
	ID         int64     `json:"id"`
	SendAt     time.Time `json:"sendAt"`
	Recipients int       `json:"recipients"`
	State      string    `json:"state"`
	MessageID  string    `json:"messageId"`
}

// ListScheduled lists the held messages of the account accessToken names,
// held or already sending; ones delivered or failed aren't listed.
// ErrInvalidToken for a refused token; anything else ErrUnavailable.
func (c *Client) ListScheduled(ctx context.Context, accessToken string) ([]Queued, error) {
	const step = "listing scheduled messages"
	var answer struct {
		Messages []queuedAnswer `json:"messages"`
	}
	if err := c.accountCall(ctx, step, c.scheduled+"/list", accessToken, nil, http.StatusOK, &answer); err != nil {
		return nil, err
	}
	out := make([]Queued, 0, len(answer.Messages))
	for _, a := range answer.Messages {
		if a.ID <= 0 || (a.State != "held" && a.State != "sending") {
			return nil, fmt.Errorf("identity: %s: an entry with id %d and state %q: %w", step, a.ID, safeCode(a.State), ErrUnavailable)
		}
		out = append(out, Queued{ID: a.ID, SendAt: a.SendAt, Recipients: a.Recipients, Sending: a.State == "sending", MessageID: a.MessageID})
	}
	return out, nil
}

// CancelScheduled takes back every recipient's copy of the held message id;
// no bounce is sent. ErrSending once a recipient was tried, ErrNotFound when
// the account holds no such message (sent, failed or never there),
// ErrInvalidToken for a refused token; anything else ErrUnavailable.
func (c *Client) CancelScheduled(ctx context.Context, accessToken string, id int64) error {
	form := url.Values{"id": {strconv.FormatInt(id, 10)}}
	return c.accountCall(ctx, "taking back a scheduled message", c.scheduled+"/cancel", accessToken, form, http.StatusNoContent, nil)
}

// ReleaseScheduled has the held message id sent now. ErrNotFound when the
// account holds no such message, ErrInvalidToken for a refused token;
// anything else ErrUnavailable.
func (c *Client) ReleaseScheduled(ctx context.Context, accessToken string, id int64) error {
	form := url.Values{"id": {strconv.FormatInt(id, 10)}}
	return c.accountCall(ctx, "releasing a scheduled message", c.scheduled+"/release", accessToken, form, http.StatusNoContent, nil)
}

// ListScheduled is Client.ListScheduled with accountID's access token,
// renewed as for ListAppPasswords.
func (t *Tokens) ListScheduled(ctx context.Context, userID, accountID string) ([]Queued, error) {
	var out []Queued
	err := t.withToken(ctx, userID, accountID, func(token string) error {
		var err error
		out, err = t.client.ListScheduled(ctx, token)
		return err
	})
	return out, err
}

// CancelScheduled is Client.CancelScheduled with accountID's access token,
// renewed as for ListAppPasswords.
func (t *Tokens) CancelScheduled(ctx context.Context, userID, accountID string, id int64) error {
	return t.withToken(ctx, userID, accountID, func(token string) error {
		return t.client.CancelScheduled(ctx, token, id)
	})
}

// ReleaseScheduled is Client.ReleaseScheduled with accountID's access token,
// renewed as for ListAppPasswords.
func (t *Tokens) ReleaseScheduled(ctx context.Context, userID, accountID string, id int64) error {
	return t.withToken(ctx, userID, accountID, func(token string) error {
		return t.client.ReleaseScheduled(ctx, token, id)
	})
}
