package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/sieve"
	"github.com/eigenpost/eigenpost/core/server/smtp"
)

// Messages for errors the mail server caused. The server's own text and
// Go's dial errors can name its host or
// address, so a response carries one of these and the error goes to the log.
const (
	MsgMailUnavailable = "Mail server did not respond"
	MsgMailSignIn      = "Sign-in to the mail server failed"
	MsgMailUnsupported = "Not supported by the mail server"
	MsgMailRefused     = "Refused by the mail server"
	MsgNotFound        = "Not found"
	MsgSentNotSaved    = "Sent, but not saved to Sent"
)

// publicMailMessage is the message a response gives for err, an error from a
// mail server or the connection to it.
func PublicMailMessage(err error) string {
	var imapReauth *imap.ErrReauthRequired
	var smtpReauth *smtp.ErrReauthRequired
	var sieveReauth *sieve.ErrReauthRequired
	var imapUnsupported *imap.ErrUnsupported
	var smtpUnsupported *smtp.ErrUnsupported
	var sieveUnsupported *sieve.ErrUnsupported
	switch {
	case IsUnavailable(err):
		return MsgMailUnavailable
	case errors.As(err, &imapReauth), errors.As(err, &smtpReauth), errors.As(err, &sieveReauth):
		return MsgMailSignIn
	case errors.As(err, &imapUnsupported), errors.As(err, &smtpUnsupported), errors.As(err, &sieveUnsupported):
		return MsgMailUnsupported
	default:
		return MsgMailRefused
	}
}

// logMailError logs err, whose text a response leaves out, with the request.
func LogMailError(r *http.Request, code string, err error) {
	slog.Default().InfoContext(r.Context(), "api: mail server error", "code", code, "accountID", r.PathValue("accountID"), "method", r.Method, "route", r.Pattern, "error", err)
}

// writeMailError writes status and code with the fixed message, logging err.
func WriteMailError(w http.ResponseWriter, r *http.Request, status int, code, message string, err error) {
	LogMailError(r, code, err)
	WriteJSON(w, status, MailErrorBody(r, code, message))
}

// mailErrorBody is the error body for code and message. An imap_unavailable
// about the request's account (AccountFromContext) also carries "host", the
// account's IMAP host in lower case, so the client can name the server that
// isn't answering.
func MailErrorBody(r *http.Request, code, message string) map[string]any {
	body := map[string]any{"error": code, "message": message}
	if a, ok := AccountFromContext(r.Context()); ok && code == "imap_unavailable" && a.IMAPHost != "" {
		body["host"] = strings.ToLower(a.IMAPHost)
	}
	return body
}

// publicRejected keeps a refused send's recipients and drops the server's
// reasons, which can name it.
func PublicRejected(rejected map[string]string) map[string]string {
	out := make(map[string]string, len(rejected))
	for address := range rejected {
		out[address] = MsgMailRefused
	}
	return out
}

// isUnavailable reports whether err means the mail server could not be
// reached or did not answer in time: an ErrUnavailable from the protocol
// packages, a connection that failed mid-command, or a deadline.
func IsUnavailable(err error) bool {
	var unavailable *imap.ErrUnavailable
	return errors.As(err, &unavailable) || imap.IsConnectionFailure(err) ||
		errors.Is(err, context.DeadlineExceeded)
}
