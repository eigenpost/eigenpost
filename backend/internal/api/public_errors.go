package api

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eigenpost/webmail/backend/internal/imap"
	"github.com/eigenpost/webmail/backend/internal/sieve"
	"github.com/eigenpost/webmail/backend/internal/smtp"
)

// Messages for errors the mail server caused. The server's own text and
// Go's dial errors can name its host or
// address, so a response carries one of these and the error goes to the log.
const (
	msgMailUnavailable = "Mail server did not respond"
	msgMailSignIn      = "Sign-in to the mail server failed"
	msgMailUnsupported = "Not supported by the mail server"
	msgMailRefused     = "Refused by the mail server"
	msgNotFound        = "Not found"
	msgSentNotSaved    = "Sent, but not saved to Sent"
)

// publicMailMessage is the message a response gives for err, an error from a
// mail server or the connection to it.
func publicMailMessage(err error) string {
	var imapReauth *imap.ErrReauthRequired
	var smtpReauth *smtp.ErrReauthRequired
	var sieveReauth *sieve.ErrReauthRequired
	var imapUnsupported *imap.ErrUnsupported
	var smtpUnsupported *smtp.ErrUnsupported
	var sieveUnsupported *sieve.ErrUnsupported
	switch {
	case isUnavailable(err):
		return msgMailUnavailable
	case errors.As(err, &imapReauth), errors.As(err, &smtpReauth), errors.As(err, &sieveReauth):
		return msgMailSignIn
	case errors.As(err, &imapUnsupported), errors.As(err, &smtpUnsupported), errors.As(err, &sieveUnsupported):
		return msgMailUnsupported
	default:
		return msgMailRefused
	}
}

// logMailError logs err, whose text a response leaves out, with the request.
func logMailError(r *http.Request, code string, err error) {
	slog.Default().InfoContext(r.Context(), "api: mail server error", "code", code, "accountID", r.PathValue("accountID"), "method", r.Method, "route", r.Pattern, "error", err)
}

// writeMailError writes status and code with the fixed message, logging err.
func writeMailError(w http.ResponseWriter, r *http.Request, status int, code, message string, err error) {
	logMailError(r, code, err)
	writeJSON(w, status, mailErrorBody(r, code, message))
}

// mailErrorBody is the error body for code and message. An imap_unavailable
// about the request's account (AccountFromContext) also carries "host", the
// account's IMAP host in lower case, so the client can name the server that
// isn't answering.
func mailErrorBody(r *http.Request, code, message string) map[string]any {
	body := map[string]any{"error": code, "message": message}
	if a, ok := AccountFromContext(r.Context()); ok && code == "imap_unavailable" && a.IMAPHost != "" {
		body["host"] = strings.ToLower(a.IMAPHost)
	}
	return body
}

// publicRejected keeps a refused send's recipients and drops the server's
// reasons, which can name it.
func publicRejected(rejected map[string]string) map[string]string {
	out := make(map[string]string, len(rejected))
	for address := range rejected {
		out[address] = msgMailRefused
	}
	return out
}

// scriptRejectedMessage is a refused script's message: the server's reason
// about the script, which the filter editor shows so the person can fix it.
// Only the reason is kept, never the error it was wrapped in.
func scriptRejectedMessage(rejected *sieve.ScriptRejected) string {
	return rejected.Error()
}
