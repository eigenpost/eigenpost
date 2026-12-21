package webmailapi

import (
	"archive/zip"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/api"
	"github.com/eigenpost/eigenpost/core/server/imap"
)

// handleDownloadAttachments implements GET .../messages/{uid}/attachments:
// every attachment-role part (with ?part=, those of the message attached
// there) in one zip, each streamed from the mail server
// into the zip as it arrives, so nothing is held whole or stored. Once the
// status is sent a failure can't be reported, and a zip cut short would look
// complete, so the connection is aborted instead.
func handleDownloadAttachments(resolve ImapResolver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		folder := r.PathValue("folder")
		uid, ok := parseUID(w, r)
		if !ok {
			return
		}
		uidValidity, ok := parseUIDValidityQuery(w, r)
		if !ok {
			return
		}

		attached := r.URL.Query().Get("part")

		withEngine(w, r, resolve, writeImapError, func(engine imap.Engine) {
			var st imap.MessageStructure
			var err error
			if attached != "" {
				st, err = engine.FetchAttachedStructure(r.Context(), folder, uid, uidValidity, attached)
			} else {
				st, err = engine.FetchStructure(r.Context(), folder, uid, uidValidity)
			}
			if err != nil {
				writeImapError(w, r, err)
				return
			}
			var parts []imap.MessagePart
			for _, p := range st.Parts {
				if p.Role == imap.PartRoleAttachment {
					parts = append(parts, p)
				}
			}
			if len(parts) == 0 {
				api.WriteJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "The message has no attachments."})
				return
			}

			h := w.Header()
			h.Set("Content-Type", "application/zip")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Content-Disposition", contentDisposition("attachment", zipName(st.Headers.Subject)))
			w.WriteHeader(http.StatusOK)

			zw := zip.NewWriter(w)
			names := zipEntryNames(parts)
			now := time.Now()
			for i, p := range parts {
				if err := writeZipEntry(r, engine, zw, folder, uid, uidValidity, p.Path, names[i], now); err != nil {
					slog.Default().Warn("api: zipping attachments failed", "accountID", r.PathValue("accountID"), "folder", folder, "uid", uid, "part", p.Path, "error", err)
					panic(http.ErrAbortHandler)
				}
			}
			if err := zw.Close(); err != nil {
				slog.Default().Warn("api: finishing attachments zip failed", "accountID", r.PathValue("accountID"), "folder", folder, "uid", uid, "error", err)
				panic(http.ErrAbortHandler)
			}
		})
	}
}

// writeZipEntry streams one part into zw as name. The part's stream holds the
// session until closed, so it is closed before the next part is asked for.
func writeZipEntry(r *http.Request, engine imap.Engine, zw *zip.Writer, folder string, uid, uidValidity uint32, path, name string, modified time.Time) error {
	body, _, err := engine.FetchBodyPart(r.Context(), folder, uid, uidValidity, path)
	if err != nil {
		return err
	}
	defer func() {
		if err := body.Close(); err != nil {
			slog.Default().Warn("api: closing attachment stream failed", "folder", folder, "uid", uid, "part", path, "error", err)
		}
	}()
	entry, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified})
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, body)
	return err
}

// zipExtensions are the extensions of types whose subtype isn't one.
var zipExtensions = map[string]string{
	"image/jpeg":               "jpg",
	"image/svg+xml":            "svg",
	"text/plain":               "txt",
	"text/calendar":            "ics",
	"message/rfc822":           "eml",
	"application/octet-stream": "bin",
	"application/msword":       "doc",
}

// fallbackName is "attachment" with an extension from mediaType, for a part
// without a usable file name.
func fallbackName(mediaType string) string {
	ext, ok := zipExtensions[mediaType]
	if !ok {
		_, sub, _ := strings.Cut(mediaType, "/")
		sub = strings.TrimPrefix(strings.TrimPrefix(sub, "x-"), "vnd.")
		sub, _, _ = strings.Cut(sub, "+")
		ext = sub[strings.LastIndex(sub, ".")+1:]
	}
	if ext == "" {
		return "attachment"
	}
	return "attachment." + ext
}

// sanitizeFileName makes name safe as a file name on any system: separators,
// characters Windows refuses and control characters become "_", and spaces
// and dots are trimmed at both ends (so ".." and hidden names are gone).
func sanitizeFileName(name string) string {
	name = strings.Map(func(c rune) rune {
		if c < 0x20 || c == 0x7f || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '_'
		}
		return c
	}, name)
	return strings.Trim(name, " .")
}

// zipEntryNames names each part's zip entry: its sanitized file name, else a
// name from its type, with " (2)", " (3)", ... before the extension of a name
// already used (compared case-insensitively, as most file systems do).
func zipEntryNames(parts []imap.MessagePart) []string {
	taken := map[string]bool{}
	out := make([]string, len(parts))
	for i, p := range parts {
		name := sanitizeFileName(p.Filename)
		if name == "" {
			name = fallbackName(p.Type)
		}
		base, ext := name, ""
		if dot := strings.LastIndex(name, "."); dot > 0 {
			base, ext = name[:dot], name[dot:]
		}
		candidate := name
		for n := 2; taken[strings.ToLower(candidate)]; n++ {
			candidate = base + " (" + strconv.Itoa(n) + ")" + ext
		}
		taken[strings.ToLower(candidate)] = true
		out[i] = candidate
	}
	return out
}

// zipName is the zip's file name: the subject, sanitized, else "attachments".
func zipName(subject string) string {
	name := sanitizeFileName(subject)
	if name == "" {
		name = "attachments"
	}
	return fmt.Sprintf("%s.zip", name)
}
