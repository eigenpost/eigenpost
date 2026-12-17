package imap

import (
	"github.com/emersion/go-imap/v2"
)

// maxListedAttachments caps the attachments a list row names: the row shows a
// few, and a message with hundreds of parts mustn't swell the page.
const maxListedAttachments = 10

// listedAttachments is bs's attachment-role parts (a message's BODYSTRUCTURE,
// as fetched alongside Envelope/Flags/Snippet in ListMessages/Search), the
// first maxListedAttachments of them. It uses the same roles as the structure
// route (structure.go's partRole), so the list's paperclip and the reading
// pane's attachment list never disagree: a message whose only extra part is
// an embedded cid: image has none. bs is nil when BODYSTRUCTURE wasn't
// requested or the server returned none: treated as "no attachments" (never
// claim one exists when we don't know).
func listedAttachments(bs imap.BodyStructure) []MessagePart {
	parts, _, _ := classifyParts(bs)
	var out []MessagePart
	for _, p := range parts {
		if p.role == PartRoleAttachment && len(out) < maxListedAttachments {
			out = append(out, p.describe())
		}
	}
	return out
}

// hasAttachment reports whether bs has a part whose role is attachment.
func hasAttachment(bs imap.BodyStructure) bool {
	return len(listedAttachments(bs)) > 0
}
