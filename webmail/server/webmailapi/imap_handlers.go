package webmailapi

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/imap"
)

// ImapResolver maps a request's {accountID} path value to the live
// imap.Engine that should serve it (matching
// NewSmtpHandlers/NewSieveHandlers's resolveConfig-closure shape).
// webmail/server/webmailapp's real resolver
// decrypts that specific Mail Account's stored connection settings and
// leases a logged-in session from the connection pool. The
// resolver returns the imap.Engine interface (not a concrete type) to keep
// NewImapHandlers testable against a fake, exactly like
// NewSmtpHandlers/NewSieveHandlers already are against smtp.Sender/
// sieve.Manager.
type ImapResolver func(ctx context.Context, accountID string) (imap.Engine, error)

// NewImapHandlers builds an http.Handler serving the mail REST endpoints
// from docs/api/, backed by resolve. Per-
// account Engine resolution (accountID -> live Session/Engine) is now a
// per-request concern (webmail/server/webmailapp) rather than one
// Engine fixed at construction time -- see ImapResolver's doc comment.
func NewImapHandlers(resolve ImapResolver, opts ...ImapHandlersOption) http.Handler {
	cfg := imapHandlersConfig{}
	for _, opt := range opts {
		opt(&cfg)
	}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders", handleListFolders(resolve, cfg.bundled))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages", handleListMessages(resolve, cfg.draftAuthors, cfg.muter))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/previews", handleFetchPreviews(resolve, cfg.previewParallelism))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/parts/{partPath...}", handleFetchBodyPart(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/structure", handleFetchStructure(resolve, cfg.authservFor, cfg.draftAuthors, cfg.calendars))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/attachments", handleDownloadAttachments(resolve))
	mux.HandleFunc("PATCH /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/flags", handleSetFlags(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/move", handleMoveMessage(resolve))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/search", handleSearch(resolve, cfg.draftAuthors))

	// Folder management. PATCH/DELETE use the
	// Go 1.22+ "{folder...}" wildcard suffix, since {folder} is the final
	// path segment for those two routes and a folder name may itself
	// contain the hierarchy delimiter (e.g. "Archive/2024") -- the same
	// reasoning already applied to {partPath...} above. The subscribe/
	// unsubscribe routes below keep the plain (non-wildcard) "{folder}"
	// this file already uses everywhere {folder} isn't the last segment
	// (e.g. ".../folders/{folder}/messages"), since Go's ServeMux only
	// allows a wildcard in the final segment -- this is an existing,
	// unchanged limitation of every non-terminal {folder} route in this
	// file, not something new introduced here.
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders", handleCreateFolder(resolve))
	mux.HandleFunc("PATCH /api/v1/accounts/{accountID}/folders/{folder...}", handleRenameFolder(resolve))
	mux.HandleFunc("DELETE /api/v1/accounts/{accountID}/folders/{folder...}", handleDeleteFolder(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/subscribe", handleSubscribeFolder(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/unsubscribe", handleUnsubscribeFolder(resolve))

	// Copy and permanent delete. The trash
	// route is deliberately not nested under .../folders/{folder}/... -- Trash
	// is always resolved internally by Engine.PermanentDelete, never a
	// caller-supplied folder, so nothing outside Trash is ever expunged.
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/messages/{uid}/copy", handleCopyMessage(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/trash/messages/{uid}/permanent-delete", handlePermanentDelete(resolve))

	// Delete all, which replaced POST .../trash/empty.
	deleteAllRuns := newDeleteAllRuns()
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/delete-all", handleDeleteAll(resolve, deleteAllRuns))
	mux.HandleFunc("GET /api/v1/accounts/{accountID}/folders/{folder}/delete-all", handleDeleteAllProgress(deleteAllRuns))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/move-uids", handleMoveUIDs(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/mark-all-read", handleMarkAllRead(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/folders/{folder}/flags-uids", handleFlagsUIDs(resolve))
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/special-folders/{role}", handleEnsureSpecialFolder(resolve))

	// Bulk actions. A single account-level
	// endpoint (not nested under one folder) since targets may span multiple
	// folders (all-folders search results).
	mux.HandleFunc("POST /api/v1/accounts/{accountID}/messages/bulk", handleBulkAction(resolve))

	return mux
}

// folderResponse / messageResponse mirror the JSON shapes documented in
// docs/api/folders-and-search.md#list-folders and
// docs/api/messages.md#list-messages.

// withEngine resolves the engine for the request's {accountID}, runs fn
// with it and closes it once fn returns. A resolve failure is written with
// writeErr and fn is not called. Anything fn defers (such as closing a
// streamed body) runs before the engine is closed.
func withEngine(w http.ResponseWriter, r *http.Request, resolve ImapResolver, writeErr func(http.ResponseWriter, *http.Request, error), fn func(engine imap.Engine)) {
	engine, err := resolve(r.Context(), r.PathValue("accountID"))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	defer closeEngine(r.Context(), engine)
	fn(engine)
}

// parseUID parses the {uid} path value as a 32-bit IMAP UID. On failure it
// writes 400 bad_request and returns false.
func parseUID(w http.ResponseWriter, r *http.Request) (uint32, bool) {
	uid64, err := strconv.ParseUint(r.PathValue("uid"), 10, 32)
	if err != nil {
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid uid path parameter: " + err.Error(),
		})
		return 0, false
	}
	return uint32(uid64), true
}

// closeEngine closes (or, for a pooled lease, releases) engine. The
// response is already decided by then, so a failure is logged.
func closeEngine(ctx context.Context, engine imap.Engine) {
	if err := engine.Close(ctx); err != nil {
		slog.Default().Warn("api: closing IMAP engine failed", "error", err)
	}
}

// Message list page size.
const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// parseListLimit reads the `limit` query parameter of a message list: absent
// or empty gives defaultListLimit; otherwise it must be an integer from 1 to
// maxListLimit. On failure it writes 400 bad_request and returns false.
func parseListLimit(w http.ResponseWriter, r *http.Request) (int, bool) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return defaultListLimit, true
	}
	limit, err := strconv.Atoi(v)
	if err != nil || limit < 1 || limit > maxListLimit {
		api.WriteJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "bad_request",
			"message": "invalid limit query parameter: want an integer from 1 to " + strconv.Itoa(maxListLimit) + ", got " + strconv.Quote(v),
		})
		return 0, false
	}
	return limit, true
}
