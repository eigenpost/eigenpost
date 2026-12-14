package smtp

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"time"
)

// ErrHoldUnsupported is a hold-until time asked of a server whose EHLO lacks
// FUTURERELEASE (RFC 4865). Nothing was sent.
var ErrHoldUnsupported = errors.New("smtp: the server can't hold a message until a later time")

// SendRaw relays an already composed message: raw goes out as the DATA
// section unchanged, from is the envelope sender and rcpts the envelope
// recipients. A message stored on the mail server for later sending is
// relayed this way, so what is sent is exactly what was stored (apart from
// what the caller rewrites first).
//
// A non-zero holdUntil asks the server to hold the message until then
// (MAIL FROM HOLDUNTIL, RFC 4865); ErrHoldUnsupported when its EHLO doesn't
// offer FUTURERELEASE.
//
// It connects, authenticates and classifies errors exactly as Send does:
// *ErrUnavailable, *ErrReauthRequired, *SendRejected, or the ctx error. As
// with Send, a recipient refused while others are accepted is not an
// error; the message was delivered and cannot be sent again for the rest.
func (c *Client) SendRaw(ctx context.Context, cfg SMTPConfig, from string, rcpts []string, raw []byte, holdUntil time.Time) error {
	var reasons []string
	if strings.TrimSpace(from) == "" {
		reasons = append(reasons, "from is required")
	}
	if len(rcpts) == 0 {
		reasons = append(reasons, "at least one recipient is required")
	}
	if len(raw) == 0 {
		reasons = append(reasons, "message is empty")
	}
	if len(reasons) > 0 {
		return &ErrInvalidMessage{Reason: strings.Join(reasons, "; ")}
	}

	_, _, err := c.deliver(ctx, cfg, from, rcpts, bytes.NewReader(raw), holdUntil)
	return err
}
