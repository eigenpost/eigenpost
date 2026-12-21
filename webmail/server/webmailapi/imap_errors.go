package webmailapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/imap"
)

// writeJunkFolderError answers a spam action whose junk folder could not
// be resolved: 422 no_junk_folder when the account has none, else
// writeImapError's mapping.
func writeJunkFolderError(w http.ResponseWriter, r *http.Request, err error) {
	var unsupported *imap.ErrUnsupported
	if errors.As(err, &unsupported) {
		api.WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":   "no_junk_folder",
			"message": "no spam folder",
		})
		return
	}
	writeImapError(w, r, err)
}

// writeImapError maps the Engine's error taxonomy to the shared error body:
//
//	ErrReauthRequired                   409 reauth_required
//	ErrUnsupported                      404 unsupported_extension
//	ErrProtectedFolder                  409 protected_folder
//	ErrUIDValidityChanged               409 uid_validity_changed
//	ErrNotFound, ErrFolderGone          404 not_found
//	ErrUnavailable, a dropped
//	connection, a deadline              502 imap_unavailable
//	anything else                       500 internal_error
//
// The last covers database, decryption and pool failures and unexpected
// server replies: the body carries a generic message and the error itself
// is only logged (writeInternalError).
func writeImapError(w http.ResponseWriter, r *http.Request, err error) {
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder
	var notFound *imap.ErrNotFound
	var staleValidity *imap.ErrUIDValidityChanged

	switch {
	case errors.As(err, &reauth):
		// 409, not 401: the Eigenpost session is fine, the stored mail
		// credentials are not, so a client must not refresh its token.
		api.WriteMailError(w, r, http.StatusConflict, "reauth_required", api.MsgMailSignIn, err)
	case errors.As(err, &unsupported):
		api.WriteMailError(w, r, http.StatusNotFound, "unsupported_extension", api.MsgMailUnsupported, err)
	case errors.As(err, &protected):
		// RenameFolder/DeleteFolder targeting a system/special-use folder
		// distinct from writeFolderMutationError's "conflict".
		api.WriteMailError(w, r, http.StatusConflict, "protected_folder", "System folders can't be changed", err)
	case errors.As(err, &staleValidity):
		// The folder was recreated, so its UIDs name other messages:
		// nothing was changed; the client reloads the folder.
		api.WriteJSON(w, http.StatusConflict, map[string]any{
			"error":   uidValidityChangedCode,
			"message": uidValidityChangedMessage,
		})
	case errors.As(err, &notFound), errors.Is(err, imap.ErrFolderGone):
		api.WriteMailError(w, r, http.StatusNotFound, "not_found", api.MsgNotFound, err)
	case api.IsUnavailable(err):
		api.WriteMailError(w, r, http.StatusBadGateway, "imap_unavailable", api.MsgMailUnavailable, err)
	default:
		api.WriteInternalError(w, r, err)
	}
}

// writeFolderMutationError maps errors from CreateFolder/RenameFolder.
// Their contract treats the server
// refusing the name (already exists, a naming policy) as 409 conflict;
// those refusals reach here as plain errors. Everything writeImapError
// classifies -- including a missing source folder (404) and a dead
// connection (502) -- keeps writeImapError's mapping.
func writeFolderMutationError(w http.ResponseWriter, r *http.Request, err error) {
	if isClassifiedImapError(err) {
		writeImapError(w, r, err)
		return
	}
	api.WriteMailError(w, r, http.StatusConflict, "conflict", "The mail server refused this name", err)
}

// isClassifiedImapError reports whether writeImapError maps err to
// something other than 500 internal_error, or err is the request's own
// context ending.
func isClassifiedImapError(err error) bool {
	var reauth *imap.ErrReauthRequired
	var unsupported *imap.ErrUnsupported
	var protected *imap.ErrProtectedFolder
	var notFound *imap.ErrNotFound
	var staleValidity *imap.ErrUIDValidityChanged
	return errors.As(err, &reauth) || errors.As(err, &unsupported) ||
		errors.As(err, &protected) || errors.As(err, &notFound) ||
		errors.As(err, &staleValidity) ||
		errors.Is(err, imap.ErrFolderGone) || api.IsUnavailable(err) ||
		errors.Is(err, context.Canceled)
}

// uidValidityChangedCode and uidValidityChangedMessage are the error body
// for imap.ErrUIDValidityChanged.
const (
	uidValidityChangedCode    = "uid_validity_changed"
	uidValidityChangedMessage = "folder changed; reload"
)

// bulkTargetError renders one bulk target's failure for the "error" field.
// A stale uidValidity starts with its code, "uid_validity_changed: …", so
// clients can tell it apart; a
// target already in its destination is "already_there"; every
// other failure is a fixed message.
func bulkTargetError(err error) string {
	var staleValidity *imap.ErrUIDValidityChanged
	if errors.As(err, &staleValidity) {
		return uidValidityChangedCode + ": " + uidValidityChangedMessage
	}
	// Already in its destination: the code alone.
	var alreadyThere *imap.ErrAlreadyThere
	if errors.As(err, &alreadyThere) {
		return "already_there"
	}
	var notInTrash *imap.ErrNotInTrash
	if errors.As(err, &notInTrash) {
		return "not_in_trash"
	}
	return api.PublicMailMessage(err)
}
