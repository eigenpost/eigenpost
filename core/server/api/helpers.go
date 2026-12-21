package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/eigenpost/eigenpost/core/server/mailadmin"
)

// Request body limits. The
// compose limit (maxComposeRequestBytes) lives with the compose body type.
const (
	// maxJSONBodyBytes caps every JSON request body except compose/send and
	// drafts.
	MaxJSONBodyBytes = 64 << 10
)

// bodyErrorStyle is the 400 a handler group answers a malformed JSON body
// with. The mail and folder routes use bad_request, the auth and account
// routes invalid_request; decodeJSON keeps each
// group's existing code and message prefix.
type bodyErrorStyle struct {
	code   string
	prefix string
}

var (
	BadRequestBody     = bodyErrorStyle{code: "bad_request", prefix: "invalid request body: "}
	InvalidRequestBody = bodyErrorStyle{code: "invalid_request", prefix: "malformed JSON request body: "}
)

// decodeJSON decodes r's body into dst, reading at most maxJSONBodyBytes.
// On failure it writes the response itself and returns false: 413
// payload_too_large for an oversized body, otherwise a 400 in style.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle) bool {
	return DecodeJSONBody(w, r, dst, style, MaxJSONBodyBytes, false, false)
}

// decodeStrictJSON is decodeJSON for a request whose shape is closed: a
// field dst doesn't have is a 400 in style, like any other malformed body.
func DecodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle) bool {
	return DecodeJSONBody(w, r, dst, style, MaxJSONBodyBytes, true, false)
}

// decodeOptionalJSON is decodeJSON for a route whose body may be absent:
// an empty body (no bytes at all) leaves dst unchanged and succeeds; any
// other body must be valid JSON as with decodeJSON.
func DecodeOptionalJSON(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle) bool {
	return DecodeJSONBody(w, r, dst, style, MaxJSONBodyBytes, false, true)
}

// decodeJSONBody decodes r's body into dst, reading at most limit bytes.
// strict refuses a field dst doesn't have; emptyOK lets an empty body
// leave dst unchanged. On failure it writes the response itself and
// returns false: 413 payload_too_large for an oversized body, otherwise a
// 400 in style.
func DecodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, style bodyErrorStyle, limit int64, strict, emptyOK bool) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	if strict {
		dec.DisallowUnknownFields()
	}
	err := dec.Decode(dst)
	switch {
	case err == nil, emptyOK && errors.Is(err, io.EOF):
		return true
	case IsBodyTooLarge(err):
		WritePayloadTooLarge(w, limit)
	default:
		WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error":   style.code,
			"message": style.prefix + err.Error(),
		})
	}
	return false
}

// isBodyTooLarge reports whether err comes from an http.MaxBytesReader
// whose limit was exceeded.
func IsBodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// writePayloadTooLarge writes 413 payload_too_large for a body over limit
// bytes.
func WritePayloadTooLarge(w http.ResponseWriter, limit int64) {
	WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
		"error":   "payload_too_large",
		"message": "request body exceeds the " + formatByteLimit(limit) + " limit",
	})
}

// formatByteLimit renders limit in MiB when it is a whole number of them,
// otherwise in KiB.
func formatByteLimit(limit int64) string {
	if limit%(1<<20) == 0 {
		return strconv.FormatInt(limit>>20, 10) + " MiB"
	}
	return strconv.FormatInt(limit>>10, 10) + " KiB"
}

// mailServerUnavailableMessage is the whole message of every 5xx other than
// 500: the mail server's host, the DNS server and the dial error stay in the
// server log: the client is never told server details.
const MailServerUnavailableMessage = "Mail server not responding."

// publicServerError returns a 5xx body with its message replaced by the
// generic one for its status, logging the replaced detail. Only the
// message changes; the error code and any other field stay.
func publicServerError(status int, v any) any {
	body, ok := v.(map[string]any)
	if !ok {
		return v
	}
	detail, has := body["message"]
	if !has {
		return v
	}
	generic := MailServerUnavailableMessage
	if status == http.StatusInternalServerError {
		generic = InternalErrorMessage
	}
	// A fixed message that names no server is kept: the client may show it.
	if detail == generic || detail == FeedUnreachableMessage {
		return v
	}
	slog.Default().Warn("api: server error", "status", status, "error", body["error"], "detail", detail)
	out := make(map[string]any, len(body))
	for k, val := range body {
		out[k] = val
	}
	out["message"] = generic
	return out
}

// internalErrorMessage is the whole message of every 500: internal error
// text (database, decryption, server replies) never reaches the client.
const InternalErrorMessage = "internal error"

// writeInternalError writes 500 internal_error with the generic message
// and logs err with the account and route. err never carries credentials
// or mail content: the protocol packages wrap server status lines and
// local failures only.
func WriteInternalError(w http.ResponseWriter, r *http.Request, err error) {
	level := slog.LevelError
	if errors.Is(err, context.Canceled) {
		// The client went away; nothing failed on our side.
		level = slog.LevelInfo
	}
	slog.Default().Log(r.Context(), level, "api: request failed", "accountID", r.PathValue("accountID"), "method", r.Method, "route", r.Pattern, "error", err)
	WriteJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   "internal_error",
		"message": InternalErrorMessage,
	})
}

// writeJSON writes v as the JSON response body. A 5xx body's message is
// replaced by a generic one (publicServerError), for every endpoint.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	if status >= http.StatusInternalServerError {
		v = publicServerError(status, v)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent; log the failure, not the body.
		slog.Default().Warn("api: writing JSON response failed", "status", status, "error", err)
	}
}

// uuidPattern matches a signature id; anything else can't be one, and
// would make Postgres fail the uuid cast.
var UUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// feedUnreachableMessage names no address, so it is safe in a 502 too.
const FeedUnreachableMessage = "Couldn't open the link"

// validKeyName is the mail server's rule for naming a send key or an app
// password: 1 to limit characters, none of them control characters.
func ValidKeyName(name string, limit int) bool {
	if !utf8.ValidString(name) {
		return false
	}
	n := utf8.RuneCountInString(name)
	return n >= 1 && n <= limit && !strings.ContainsFunc(name, unicode.IsControl)
}

func WriteMailAdminError(w http.ResponseWriter, r *http.Request, err error) {
	var unavailable *mailadmin.ErrUnavailable
	var rejected *mailadmin.ErrRejected
	switch {
	case errors.Is(err, auth.ErrNotAdministrator):
		WriteJSON(w, http.StatusForbidden, map[string]any{"error": "administrator_required", "message": "administrators only"})
	case errors.As(err, &unavailable), errors.Is(err, mailadmin.ErrForbidden):
		// A refused administrator password is the operator's to fix; the log
		// says which it was. Neither error carries the password.
		slog.Default().ErrorContext(r.Context(), "admin: the bundled mail server didn't answer", "error", err)
		WriteJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "mail_server_unavailable", "message": "The mail server didn't answer."})
	case errors.Is(err, mailadmin.ErrAddressTaken):
		WriteJSON(w, http.StatusConflict, map[string]any{"error": "exists", "message": "That's already there."})
	case errors.Is(err, mailadmin.ErrNotFound):
		WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "not found"})
	case errors.Is(err, mailadmin.ErrNotSupported):
		WriteJSON(w, http.StatusConflict, map[string]any{"error": "not_supported", "message": "Needs the Eigenpost build of mox."})
	case errors.As(err, &rejected):
		WriteMailServerRefusal(w, r, "", err)
	default:
		WriteInternalError(w, r, err)
	}
}

func WriteInvalid(w http.ResponseWriter, field, message string) {
	WriteJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "field": field, "message": message})
}

// normalDomain is a domain as mox stores it: lower case, without surrounding
// space or a trailing dot.
func NormalDomain(d string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
}

// writeMailServerRefusal answers a refusal from the mail server as
// invalid_request naming field ("" for none), with the server's words only in
// the log. Any other error is answered as writeMailAdminError does.
func WriteMailServerRefusal(w http.ResponseWriter, r *http.Request, field string, err error) {
	var rejected *mailadmin.ErrRejected
	if !errors.As(err, &rejected) {
		WriteMailAdminError(w, r, err)
		return
	}
	slog.Default().WarnContext(r.Context(), "admin: the bundled mail server refused a change",
		"method", r.Method, "path", r.URL.Path, "field", field, "error", err)
	out := map[string]any{"error": "invalid_request", "message": RefusedMessage}
	if field != "" {
		out["field"] = field
	}
	WriteJSON(w, http.StatusBadRequest, out)
}

// appPasswordJSON is an app password as the contract shows it; never its
// value, which only the person sees, once.
func AppPasswordJSON(id int64, name, scope string, created, lastUsed time.Time, lastAddress string) map[string]any {
	var used any
	if !lastUsed.IsZero() {
		used = lastUsed.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"id": strconv.FormatInt(id, 10), "name": name, "scope": scope,
		"createdAt": created.UTC().Format(time.RFC3339), "lastUsedAt": used, "lastAddress": lastAddress,
	}
}

// refusedMessage is what the dashboard is told when the mail server refuses
// a change Eigenpost let through.
const RefusedMessage = "The mail server refused the change."
