package imap

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	imapv2 "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// TestPermanentDelete_UIDExpunge proves Session.PermanentDelete resolves
// Trash internally, flags the target UID \Deleted, and removes exactly that
// message via UID EXPUNGE when the server advertises UIDPLUS -- leaving
// every other message (in Trash or elsewhere) untouched.
func TestPermanentDelete_UIDExpunge(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages:    []fakeMessage{{UID: 1, Subject: "keep-in-inbox", Body: "body"}},
		},
		{
			Name:        "Trash",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 10, Subject: "delete-me", Body: "body"},
				{UID: 11, Subject: "keep-in-trash", Body: "body"},
			},
		},
	}
	// Default fake server capabilities include UIDPLUS.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(folders))

	if err := s.PermanentDelete(ctx, 10, 0); err != nil {
		t.Fatalf("PermanentDelete() error = %v, want nil", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", []uint32{11})
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
}

// noUIDPlusTrashFolders is a Trash with UID 10 to delete and UID 11 that
// another client already flagged \Deleted.
func noUIDPlusTrashFolders() []fakeFolder {
	return []fakeFolder{
		{
			Name:        "Trash",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 10, Subject: "delete-me", Body: "body"},
				{UID: 11, Subject: "flagged-elsewhere", Body: "body", Flags: []string{`\Deleted`}},
			},
		},
	}
}

// TestPermanentDelete_NoUIDPlus_ErrUnsupported: without UIDPLUS a permanent
// delete returns ErrUnsupported and removes nothing; it never sends a plain
// EXPUNGE, which would also remove UID 11.
func TestPermanentDelete_NoUIDPlus_ErrUnsupported(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(noUIDPlusTrashFolders()), withCapabilities(capsNoMoveNoUIDPlus))

	err := s.PermanentDelete(ctx, 10, 0)
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Fatalf("PermanentDelete() error = %v, want ErrUnsupported", err)
	}

	assertFolderMessageUIDs(t, srv, "Trash", []uint32{10, 11})
	assertNeverSent(t, srv, "EXPUNGE", "UID EXPUNGE")
}

// TestPermanentDelete_TrashUnresolved_ErrUnsupported proves PermanentDelete
// returns ErrUnsupported (mirroring ResolveSpecialFolder's own contract)
// when no folder resolves to Trash, and never falls back to operating on any
// other, caller-implied folder.
func TestPermanentDelete_TrashUnresolved_ErrUnsupported(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
		{Name: "Random", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders(folders))

	err := s.PermanentDelete(ctx, 1, 0)
	if err == nil {
		t.Fatalf("PermanentDelete() error = nil, want ErrUnsupported")
	}
	var unsupported *ErrUnsupported
	if !errors.As(err, &unsupported) {
		t.Errorf("PermanentDelete() error = %v, want ErrUnsupported", err)
	}
}

// TestDeleteAll covers delete all: only UIDs below
// uidNext are touched, Trash, Junk and accounts without Trash delete for
// good, anything else moves to Trash, and the folder is never fetched.
func TestDeleteAll(t *testing.T) {
	t.Parallel()
	msg := func(uid uint32, flags ...string) fakeMessage {
		return fakeMessage{UID: uid, Subject: "s", Body: "body", Flags: flags}
	}
	account := func(folder string, attrs []string, msgs ...fakeMessage) []fakeFolder {
		return []fakeFolder{
			{Name: folder, Delimiter: "/", Attributes: attrs, UIDValidity: 5, Messages: msgs},
			{Name: "Other", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 2},
		}
	}
	trash := fakeFolder{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 7, Messages: []fakeMessage{msg(10)}}

	tests := []struct {
		name         string
		folders      []fakeFolder
		caps         []string
		folder       string
		uidNext      uint32
		want         DeleteAllResult
		wantLeft     []uint32
		wantInTrash  []uint32
		wantExpunges int
	}{
		{
			name:        "moves below uidNext to Trash, with COPYUID's ranges",
			folders:     append(account("INBOX", []string{`\HasNoChildren`}, msg(1), msg(2), msg(3), msg(4)), trash),
			folder:      "INBOX",
			uidNext:     4,
			want:        DeleteAllResult{Count: 3, Result: DeleteAllMoved, Moved: &MovedUIDs{Folder: "Trash", UIDValidity: 7, UIDs: []UIDRange{{First: 11, Last: 13}}}},
			wantLeft:    []uint32{4},
			wantInTrash: []uint32{10, 11, 12, 13},
		},
		{
			name:        "a gap in the UIDs: the count is real messages, not the range",
			folders:     append(account("INBOX", []string{`\HasNoChildren`}, msg(5), msg(9), msg(12)), trash),
			folder:      "INBOX",
			uidNext:     10,
			want:        DeleteAllResult{Count: 2, Result: DeleteAllMoved, Moved: &MovedUIDs{Folder: "Trash", UIDValidity: 7, UIDs: []UIDRange{{First: 11, Last: 12}}}},
			wantLeft:    []uint32{12},
			wantInTrash: []uint32{10, 11, 12},
		},
		{
			name:         "in Trash: deleted, a later \\Deleted message stays",
			folders:      []fakeFolder{{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 5, Messages: []fakeMessage{msg(1), msg(2), msg(3, `\Deleted`)}}},
			folder:       "Trash",
			uidNext:      3,
			want:         DeleteAllResult{Count: 2, Result: DeleteAllDeleted},
			wantLeft:     []uint32{3},
			wantExpunges: 1,
		},
		{
			name:         "in Spam by its role: deleted",
			folders:      append(account("Spam", []string{`\HasNoChildren`, `\Junk`}, msg(1), msg(2), msg(3)), trash),
			folder:       "Spam",
			uidNext:      3,
			want:         DeleteAllResult{Count: 2, Result: DeleteAllDeleted},
			wantLeft:     []uint32{3},
			wantInTrash:  []uint32{10},
			wantExpunges: 1,
		},
		{
			name:         "in Junk by its name: deleted",
			folders:      append(account("Junk", []string{`\HasNoChildren`}, msg(1), msg(2)), trash),
			folder:       "Junk",
			uidNext:      3,
			want:         DeleteAllResult{Count: 2, Result: DeleteAllDeleted},
			wantInTrash:  []uint32{10},
			wantExpunges: 1,
		},
		{
			name:         "no Trash: deleted",
			folders:      account("INBOX", []string{`\HasNoChildren`}, msg(1), msg(2), msg(3)),
			folder:       "INBOX",
			uidNext:      3,
			want:         DeleteAllResult{Count: 2, Result: DeleteAllDeleted},
			wantLeft:     []uint32{3},
			wantExpunges: 1,
		},
		{
			name:        "uidNext 1: nothing can be below it",
			folders:     append(account("INBOX", []string{`\HasNoChildren`}, msg(1)), trash),
			folder:      "INBOX",
			uidNext:     1,
			want:        DeleteAllResult{Count: 0, Result: DeleteAllMoved},
			wantLeft:    []uint32{1},
			wantInTrash: []uint32{10},
		},
		{
			name:        "every message arrived after the snapshot",
			folders:     append(account("INBOX", []string{`\HasNoChildren`}, msg(5)), trash),
			folder:      "INBOX",
			uidNext:     3,
			want:        DeleteAllResult{Count: 0, Result: DeleteAllMoved},
			wantLeft:    []uint32{5},
			wantInTrash: []uint32{10},
		},
		{
			name:     "an empty Trash still answers deleted",
			folders:  []fakeFolder{{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 5}},
			folder:   "Trash",
			uidNext:  9,
			want:     DeleteAllResult{Count: 0, Result: DeleteAllDeleted},
			wantLeft: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			opts := []fakeServerOption{withFolders(tt.folders), imaptest.WithCopyUIDSets()}
			if tt.caps != nil {
				opts = append(opts, withCapabilities(tt.caps))
			}
			srv, s := connectFakeSession(t, ctx, opts...)

			got, err := s.DeleteAll(ctx, tt.folder, 5, tt.uidNext, nil)
			if err != nil {
				t.Fatalf("DeleteAll() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("DeleteAll() = %+v (moved %+v), want %+v (moved %+v)", got, got.Moved, tt.want, tt.want.Moved)
			}
			assertFolderMessageUIDs(t, srv, tt.folder, tt.wantLeft)
			if tt.folder != "Trash" && slices.ContainsFunc(tt.folders, func(f fakeFolder) bool { return f.Name == "Trash" }) {
				assertFolderMessageUIDs(t, srv, "Trash", tt.wantInTrash)
			}
			if n := srv.CountCommand("UID EXPUNGE"); n != tt.wantExpunges {
				t.Errorf("UID EXPUNGE sent %d times, want %d", n, tt.wantExpunges)
			}
			if n := srv.CountCommand("EXPUNGE"); n != 0 {
				t.Errorf("plain EXPUNGE sent %d times, want never", n)
			}
			if n := srv.CountCommand("UID FETCH") + srv.CountCommand("FETCH"); n != 0 {
				t.Errorf("FETCH sent %d times, want never: the folder is not loaded", n)
			}
		})
	}
}

// TestDeleteAll_Batches: a folder over one batch is worked through in
// batches of deleteAllBatch, progress heard before the first and after
// each, and the batches' COPYUID joined into one Undo range.
func TestDeleteAll_Batches(t *testing.T) {
	t.Parallel()
	const n = 2*deleteAllBatch + 201
	// Each server gets its own messages: the fake server changes them in place.
	many := func() []fakeMessage {
		msgs := make([]fakeMessage, n)
		for i := range msgs {
			msgs[i] = fakeMessage{UID: uint32(i + 1), Subject: "s", Body: "body"}
		}
		return msgs
	}
	wantProgress := [][2]uint32{{0, n}, {deleteAllBatch, n}, {2 * deleteAllBatch, n}, {n, n}}

	tests := []struct {
		name    string
		folder  string
		folders []fakeFolder
		verb    string
		want    DeleteAllResult
	}{
		{
			name:    "Empty Trash",
			folder:  "Trash",
			folders: []fakeFolder{{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 5, Messages: many()}},
			verb:    "UID EXPUNGE",
			want:    DeleteAllResult{Count: n, Result: DeleteAllDeleted},
		},
		{
			name:   "Delete all to Trash",
			folder: "INBOX",
			folders: []fakeFolder{
				{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 5, Messages: many()},
				{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 7},
			},
			verb: "UID MOVE",
			want: DeleteAllResult{Count: n, Result: DeleteAllMoved, Moved: &MovedUIDs{Folder: "Trash", UIDValidity: 7, UIDs: []UIDRange{{First: 1, Last: n}}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			srv, s := connectFakeSession(t, ctx, withFolders(tt.folders), imaptest.WithCopyUIDSets())

			var progress [][2]uint32
			got, err := s.DeleteAll(ctx, tt.folder, 5, n+1, func(done, total uint32) { progress = append(progress, [2]uint32{done, total}) })
			if err != nil {
				t.Fatalf("DeleteAll() error = %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("DeleteAll() = %+v (moved %+v), want %+v (moved %+v)", got, got.Moved, tt.want, tt.want.Moved)
			}
			if !reflect.DeepEqual(progress, wantProgress) {
				t.Errorf("progress = %v, want %v", progress, wantProgress)
			}
			if c := srv.CountCommand(tt.verb); c != 3 {
				t.Errorf("%s sent %d times, want 3 batches", tt.verb, c)
			}
			assertFolderMessageUIDs(t, srv, tt.folder, nil)
		})
	}
}

// TestAddMoved: batches' destination ranges join when they touch, and one
// batch without COPYUID or under another UIDVALIDITY loses the whole set.
func TestAddMoved(t *testing.T) {
	t.Parallel()
	m := func(validity uint32, ranges ...UIDRange) *MovedUIDs {
		return &MovedUIDs{Folder: "Trash", UIDValidity: validity, UIDs: ranges}
	}
	tests := []struct {
		name      string
		batches   []*MovedUIDs
		want      *MovedUIDs
		wantKnown bool
	}{
		{"touching ranges join", []*MovedUIDs{m(7, UIDRange{1, 500}), m(7, UIDRange{501, 1000})}, m(7, UIDRange{1, 1000}), true},
		{"a gap stays", []*MovedUIDs{m(7, UIDRange{1, 5}), m(7, UIDRange{9, 9})}, m(7, UIDRange{1, 5}, UIDRange{9, 9}), true},
		{"out of order", []*MovedUIDs{m(7, UIDRange{10, 12}), m(7, UIDRange{1, 9})}, m(7, UIDRange{1, 12}), true},
		{"no COPYUID in one batch", []*MovedUIDs{m(7, UIDRange{1, 5}), nil, m(7, UIDRange{6, 9})}, nil, false},
		{"another UIDVALIDITY", []*MovedUIDs{m(7, UIDRange{1, 5}), m(8, UIDRange{6, 9})}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got *MovedUIDs
			known := true
			for _, b := range tt.batches {
				got, known = addMoved(got, known, b)
			}
			if known != tt.wantKnown || !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("addMoved = %+v, %v; want %+v, %v", got, known, tt.want, tt.wantKnown)
			}
		})
	}
}

func TestDeleteAll_Errors(t *testing.T) {
	t.Parallel()
	msg := func(uid uint32) fakeMessage { return fakeMessage{UID: uid, Subject: "s", Body: "body"} }
	inbox := fakeFolder{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 5, Messages: []fakeMessage{msg(1), msg(2)}}
	trash := fakeFolder{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 7}

	t.Run("stale uidValidity: nothing is touched", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{inbox, trash}))
		_, err := s.DeleteAll(ctx, "INBOX", 4, 3, nil)
		var stale *ErrUIDValidityChanged
		if !errors.As(err, &stale) {
			t.Fatalf("error = %v, want *ErrUIDValidityChanged", err)
		}
		assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2})
		for _, verb := range []string{"UID SEARCH", "UID STORE", "UID MOVE", "UID EXPUNGE"} {
			if n := srv.CountCommand(verb); n != 0 {
				t.Errorf("%s sent %d times, want never", verb, n)
			}
		}
	})

	t.Run("without UIDPLUS a permanent delete never EXPUNGEs the whole folder", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv, s := connectFakeSession(t, ctx,
			withFolders([]fakeFolder{{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 5, Messages: []fakeMessage{msg(1)}}}),
			withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "MOVE"}))
		_, err := s.DeleteAll(ctx, "Trash", 5, 2, nil)
		var unsupported *ErrUnsupported
		if !errors.As(err, &unsupported) || unsupported.Capability != "UIDPLUS" {
			t.Fatalf("error = %v, want *ErrUnsupported{UIDPLUS}", err)
		}
		if n := srv.CountCommand("EXPUNGE"); n != 0 {
			t.Errorf("plain EXPUNGE sent %d times, want never", n)
		}
		assertFolderMessageUIDs(t, srv, "Trash", []uint32{1})
	})

	t.Run("cancelled before anything is sent", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv, s := connectFakeSession(t, ctx, withFolders([]fakeFolder{inbox, trash}))
		done, stop := context.WithCancel(ctx)
		stop()
		if _, err := s.DeleteAll(done, "INBOX", 5, 3, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
		assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1, 2})
	})
}

// TestMovedUIDsFromMoveData: moved is COPYUID's destination set as [first,
// last] ranges, or nil when the server reported none.
func TestMovedUIDsFromMoveData(t *testing.T) {
	t.Parallel()
	r := func(start, stop imapv2.UID) imapv2.UIDRange { return imapv2.UIDRange{Start: start, Stop: stop} }
	tests := []struct {
		name string
		data *imapclient.MoveData
		want *MovedUIDs
	}{
		{name: "no data"},
		{name: "no COPYUID", data: &imapclient.MoveData{}},
		{name: "no uidValidity", data: &imapclient.MoveData{DestUIDs: imapv2.UIDSet{r(1, 2)}}},
		{name: "empty set", data: &imapclient.MoveData{UIDValidity: 7, DestUIDs: imapv2.UIDSet{}}},
		{name: "a star", data: &imapclient.MoveData{UIDValidity: 7, DestUIDs: imapv2.UIDSet{r(5, 0)}}},
		{
			name: "one range",
			data: &imapclient.MoveData{UIDValidity: 7, DestUIDs: imapv2.UIDSet{r(101, 5087)}},
			want: &MovedUIDs{Folder: "Trash", UIDValidity: 7, UIDs: []UIDRange{{First: 101, Last: 5087}}},
		},
		{
			name: "several ranges, one written backwards",
			data: &imapclient.MoveData{UIDValidity: 7, DestUIDs: imapv2.UIDSet{r(1, 3), r(9, 6), r(12, 12)}},
			want: &MovedUIDs{Folder: "Trash", UIDValidity: 7, UIDs: []UIDRange{{First: 1, Last: 3}, {First: 6, Last: 9}, {First: 12, Last: 12}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := movedUIDsFromMoveData("Trash", tt.data); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("movedUIDsFromMoveData() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestMoveUIDs covers Undo of Delete all.
func TestMoveUIDs(t *testing.T) {
	t.Parallel()
	msg := func(uid uint32) fakeMessage { return fakeMessage{UID: uid, Subject: "s", Body: "body"} }
	folders := func() []fakeFolder {
		return []fakeFolder{
			{Name: "INBOX", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
			{Name: "Trash", Delimiter: "/", Attributes: []string{`\HasNoChildren`, `\Trash`}, UIDValidity: 7, Messages: []fakeMessage{msg(11), msg(12), msg(13), msg(20)}},
		}
	}
	tests := []struct {
		name        string
		uidValidity uint32
		uids        []UIDRange
		dest        string
		wantErr     string
		wantTrash   []uint32
		wantInbox   int
	}{
		{name: "ranges move back", uidValidity: 7, uids: []UIDRange{{First: 11, Last: 12}, {First: 20, Last: 20}}, dest: "INBOX", wantTrash: []uint32{13}, wantInbox: 3},
		{name: "UIDs no longer there are skipped", uidValidity: 7, uids: []UIDRange{{First: 13, Last: 19}}, dest: "INBOX", wantTrash: []uint32{11, 12, 20}, wantInbox: 1},
		{name: "stale uidValidity", uidValidity: 6, uids: []UIDRange{{First: 11, Last: 13}}, dest: "INBOX", wantErr: "uid_validity_changed", wantTrash: []uint32{11, 12, 13, 20}},
		{name: "destination gone", uidValidity: 7, uids: []UIDRange{{First: 11, Last: 13}}, dest: "Gone", wantErr: "not_found", wantTrash: []uint32{11, 12, 13, 20}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			srv, s := connectFakeSession(t, ctx, withFolders(folders()))

			err := s.MoveUIDs(ctx, "Trash", tt.uidValidity, tt.uids, tt.dest)
			if got := spamErrorKind(err); got != tt.wantErr {
				t.Fatalf("MoveUIDs() error = %v (%q), want %q", err, got, tt.wantErr)
			}
			assertFolderMessageUIDs(t, srv, "Trash", tt.wantTrash)
			if n := len(srv.MessagesIn("INBOX")); n != tt.wantInbox {
				t.Errorf("INBOX holds %d messages, want %d", n, tt.wantInbox)
			}
			if tt.wantErr == "" && srv.CountCommand("UID MOVE") != 1 {
				t.Errorf("UID MOVE sent %d times, want one", srv.CountCommand("UID MOVE"))
			}
		})
	}
}
