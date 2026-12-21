package webmailapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/smtp"
)

// originalSource is the checked originals of a forward as attachment
// (the request's "attachOriginals").
// Each attachment it hands out streams its message from IMAP
// (FetchBodyPart "-") straight into the composed message, so the API layer
// never holds it: a send composes it twice (delivery, then the Sent copy)
// from two fetches, a draft once, and the composed message is the only
// whole copy in memory at any time.
type originalSource struct {
	engine    imap.Engine
	originals []checkedOriginal
	readers   []*partStream
}

// checkedOriginal is one message to attach, with the file name and size its
// attachment takes.
type checkedOriginal struct {
	ref      composeAttachOriginal
	filename string
	size     int64
}

// checkOriginals confirms every ref names a message under its uidValidity
// before anything is sent or saved: a stale uidValidity is
// *imap.ErrUIDValidityChanged (409), a missing message *imap.ErrNotFound
// (404). It asks once per folder, and reads the subjects for the file names
// from the same summaries.
func checkOriginals(ctx context.Context, engine imap.Engine, refs []composeAttachOriginal) (*originalSource, error) {
	uids := make(map[string][]uint32)
	var folders []string
	for _, ref := range refs {
		if _, seen := uids[ref.Folder]; !seen {
			folders = append(folders, ref.Folder)
		}
		uids[ref.Folder] = append(uids[ref.Folder], ref.UID)
	}
	rows := make(map[string]map[uint32]imap.MessageSummary, len(folders))
	validity := make(map[string]uint32, len(folders))
	for _, folder := range folders {
		found, uidValidity, err := engine.FetchMessagesByUID(ctx, folder, uids[folder], true)
		if err != nil {
			return nil, err
		}
		validity[folder] = uidValidity
		rows[folder] = make(map[uint32]imap.MessageSummary, len(found))
		for _, row := range found {
			rows[folder][row.UID] = row
		}
	}
	source := &originalSource{engine: engine}
	for _, ref := range refs {
		if got := validity[ref.Folder]; got != ref.UIDValidity {
			return nil, &imap.ErrUIDValidityChanged{Folder: ref.Folder, Want: ref.UIDValidity, Got: got}
		}
		row, ok := rows[ref.Folder][ref.UID]
		if !ok {
			return nil, &imap.ErrNotFound{Folder: ref.Folder, UID: ref.UID}
		}
		source.originals = append(source.originals, checkedOriginal{
			ref:      ref,
			filename: originalFilename(row.Envelope.Subject),
			size:     int64(row.Size),
		})
	}
	return source, nil
}

// attachments returns fresh message/rfc822 attachments of the originals, in
// the order they were named. Each one's content is fetched on the first read
// and released at its end; call release once the message is composed for
// whatever was left open.
func (o *originalSource) attachments(ctx context.Context) []smtp.Attachment {
	out := make([]smtp.Attachment, 0, len(o.originals))
	for _, original := range o.originals {
		ref := original.ref
		r := &partStream{ctx: ctx, engine: o.engine, folder: ref.Folder, uid: ref.UID, uidValidity: ref.UIDValidity, path: "-"}
		o.readers = append(o.readers, r)
		out = append(out, smtp.Attachment{
			Filename: original.filename,
			MIMEType: "message/rfc822",
			Content:  r,
			Raw:      true,
			Size:     original.size,
		})
	}
	return out
}

// err returns the first IMAP failure behind an attachment's content (the
// fetch, the stream, its end), so a failed compose answers with the IMAP
// error (writeImapError) rather than as an invalid message.
func (o *originalSource) err() error { return streamsErr(o.readers) }

// release closes every stream not read to its end (a compose that stopped
// early), which frees the IMAP session for the next command.
func (o *originalSource) release() { releaseStreams(o.readers) }

func streamsErr(streams []*partStream) error {
	for _, r := range streams {
		if r.err != nil {
			return r.err
		}
	}
	return nil
}

func releaseStreams(streams []*partStream) {
	for _, r := range streams {
		r.close()
	}
}

// partStream streams one part of a stored message from FetchBodyPart
// (path "-" is the whole message), opened on the first Read and closed as
// soon as it reaches EOF: the session serves no other command while the
// stream is open.
type partStream struct {
	ctx         context.Context
	engine      imap.Engine
	folder      string
	uid         uint32
	uidValidity uint32
	path        string
	rc          io.ReadCloser
	done        bool
	err         error
}

func (r *partStream) Read(p []byte) (int, error) {
	switch {
	case r.err != nil:
		return 0, r.err
	case r.done:
		return 0, io.EOF
	}
	if r.rc == nil {
		rc, _, err := r.engine.FetchBodyPart(r.ctx, r.folder, r.uid, r.uidValidity, r.path)
		if err != nil {
			r.err = err
			return 0, err
		}
		r.rc = rc
	}
	n, err := r.rc.Read(p)
	switch {
	case errors.Is(err, io.EOF):
		r.done = true
		cerr := r.rc.Close()
		r.rc = nil
		if cerr != nil {
			r.err = cerr
			return n, cerr
		}
		return n, io.EOF
	case err != nil:
		r.err = err
	}
	return n, err
}

func (r *partStream) close() {
	if r.rc == nil {
		return
	}
	if err := r.rc.Close(); err != nil {
		slog.Default().Warn("api: closing a streamed part failed", "folder", r.folder, "uid", r.uid, "path", r.path, "error", err)
	}
	r.rc = nil
}

// maxOriginalFilenameRunes bounds the subject part of the attachment's
// file name.
const maxOriginalFilenameRunes = 100

// originalFilename is the attached original's file name: its subject with
// control and format characters (CR, LF, bidi overrides, ...) and
// `/\:*?"<>|` removed, whitespace runs collapsed to one space, leading and
// trailing spaces and dots trimmed, at most maxOriginalFilenameRunes, plus
// ".eml"; "message.eml" when nothing is left.
func originalFilename(subject string) string {
	var b strings.Builder
	pendingSpace := false
	for _, c := range subject {
		switch {
		case unicode.IsSpace(c):
			pendingSpace = b.Len() > 0
			continue
		case unicode.IsControl(c), unicode.Is(unicode.Cf, c), strings.ContainsRune(`/\:*?"<>|`, c):
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		b.WriteRune(c)
	}
	name := strings.Trim(b.String(), " .")
	if utf8.RuneCountInString(name) > maxOriginalFilenameRunes {
		name = string([]rune(name)[:maxOriginalFilenameRunes])
		name = strings.TrimRight(name, " .")
	}
	if name == "" {
		name = "message"
	}
	return name + ".eml"
}
