package imap

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestSetFlags_AddRemove proves Session.SetFlags issues a STORE that adds
// and/or removes flags on the target UID (add ["\\Seen"] to mark read,
// remove ["\\Seen"] to mark unread).
func TestSetFlags_AddRemove(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		initial    []string
		add        []string
		remove     []string
		wantFlags  []string
		wantAbsent []string
	}{
		{
			name:      "mark read (add \\Seen)",
			initial:   nil,
			add:       []string{`\Seen`},
			remove:    nil,
			wantFlags: []string{`\Seen`},
		},
		{
			name:       "mark unread (remove \\Seen)",
			initial:    []string{`\Seen`},
			add:        nil,
			remove:     []string{`\Seen`},
			wantAbsent: []string{`\Seen`},
		},
		{
			name:       "add and remove different flags in one call",
			initial:    []string{`\Flagged`},
			add:        []string{`\Seen`},
			remove:     []string{`\Flagged`},
			wantFlags:  []string{`\Seen`},
			wantAbsent: []string{`\Flagged`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folders := []fakeFolder{
				{
					Name:        "INBOX",
					Delimiter:   "/",
					Attributes:  []string{`\HasNoChildren`},
					UIDValidity: 1,
					Exists:      1,
					Messages: []fakeMessage{
						{UID: 1, Subject: "hi", Body: "body", Flags: append([]string{}, tt.initial...)},
					},
				},
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, s := connectFakeSession(t, ctx, withFolders(folders))

			if err := s.SetFlags(ctx, "INBOX", 1, 0, tt.add, tt.remove); err != nil {
				t.Fatalf("SetFlags() error = %v, want nil", err)
			}

			got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
			if err != nil {
				t.Fatalf("ListMessages() error = %v, want nil", err)
			}
			if len(got) != 1 {
				t.Fatalf("ListMessages() returned %d messages, want 1", len(got))
			}

			for _, want := range tt.wantFlags {
				if !containsFold(got[0].Flags, want) {
					t.Errorf("Flags = %v, want to contain %q", got[0].Flags, want)
				}
			}
			for _, notWant := range tt.wantAbsent {
				if containsFold(got[0].Flags, notWant) {
					t.Errorf("Flags = %v, want %q absent", got[0].Flags, notWant)
				}
			}
		})
	}
}

// TestMove_DestFolderNotFound proves Move's contract that a nonexistent
// destFolder (the server's NO [TRYCREATE]) returns ErrNotFound for it, which
// the API maps to 404 not_found, and none of the other sentinel types.
func TestMove_DestFolderNotFound(t *testing.T) {
	t.Parallel()
	folders := []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages:    []fakeMessage{{UID: 1, Subject: "hi", Body: "body"}},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx, withFolders(folders))

	dest, err := s.Move(ctx, "INBOX", 1, 0, "NoSuchFolder")
	ok := dest.Known
	if err == nil {
		t.Fatalf("Move() error = nil, want ErrNotFound")
	}
	if ok {
		t.Errorf("Move() ok = true on error, want false")
	}

	var unavailable *ErrUnavailable
	var reauth *ErrReauthRequired
	var unsupported *ErrUnsupported
	if errors.As(err, &unavailable) || errors.As(err, &reauth) || errors.As(err, &unsupported) {
		t.Errorf("Move() error = %v, want none of the three sentinel types", err)
	}
	var notFound *ErrNotFound
	if !errors.As(err, &notFound) || notFound.Folder != "NoSuchFolder" || notFound.UID != 0 {
		t.Errorf("Move() error = %v, want *ErrNotFound for folder NoSuchFolder", err)
	}
}

// assertFolderMessageUIDs asserts the fake server's current in-memory state
// for folder contains exactly the given set of UIDs (order-independent),
// proving Move actually mutated the server-side folder contents rather than
// just returning success.
func assertFolderMessageUIDs(t *testing.T, srv *fakeIMAPServer, folder string, want []uint32) {
	t.Helper()

	var got []uint32
	for _, m := range srv.MessagesIn(folder) {
		got = append(got, m.UID)
	}

	if len(got) != len(want) {
		t.Fatalf("folder %q messages = %v, want %v", folder, got, want)
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("folder %q messages = %v, want to contain UID %d", folder, got, w)
		}
	}
}

// Capability sets for the move-fallback tests.
var (
	capsNoMove          = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS"}
	capsNoMoveNoUIDPlus = []string{"IMAP4rev1", "AUTH=PLAIN", "IDLE"}
)

// moveFallbackFolders is INBOX with UID 1 already flagged \Deleted by
// another client and UID 2 to move, plus an empty Archive.
func moveFallbackFolders() []fakeFolder {
	return []fakeFolder{
		{
			Name:        "INBOX",
			Delimiter:   "/",
			Attributes:  []string{`\HasNoChildren`},
			UIDValidity: 1,
			Messages: []fakeMessage{
				{UID: 1, Subject: "flagged-elsewhere", Body: "b1", Flags: []string{`\Deleted`}},
				{UID: 2, Subject: "move-me", Body: "b2"},
			},
		},
		{Name: "Archive", Delimiter: "/", Attributes: []string{`\HasNoChildren`}, UIDValidity: 1},
	}
}

// connectFakeSession starts a fake server with opts and returns a session
// connected to it, closed at test end.
func connectFakeSession(t *testing.T, ctx context.Context, opts ...fakeServerOption) (*fakeIMAPServer, *Session) {
	t.Helper()
	srv := newFakeIMAPServer(t, opts...)
	t.Cleanup(srv.Close)

	s := &Session{}
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v, want nil", err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return srv, s
}

// assertNotFlaggedDeleted fails if uid in folder carries \Deleted.
func assertNotFlaggedDeleted(t *testing.T, srv *fakeIMAPServer, folder string, uid uint32) {
	t.Helper()
	for _, m := range srv.MessagesIn(folder) {
		if m.UID == uid {
			if containsFold(m.Flags, `\Deleted`) {
				t.Errorf("folder %q uid %d flags = %v, want no \\Deleted", folder, uid, m.Flags)
			}
			return
		}
	}
	t.Errorf("folder %q has no uid %d", folder, uid)
}

// assertNeverSent fails if the fake server received any of verbs.
func assertNeverSent(t *testing.T, srv *fakeIMAPServer, verbs ...string) {
	t.Helper()
	for _, got := range srv.Commands() {
		for _, v := range verbs {
			if got == v {
				t.Errorf("server received %q, want it never sent (commands: %v)", v, srv.Commands())
			}
		}
	}
}

// TestMove_NoMove_UIDPlus_KeepsOtherDeleted: without MOVE but with UIDPLUS
// the message moves via UID COPY + UID STORE + UID EXPUNGE, and a message
// another client already flagged \Deleted in the source folder survives.
func TestMove_NoMove_UIDPlus_KeepsOtherDeleted(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx,
		withFolders(moveFallbackFolders()), withCapabilities(capsNoMove))

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Move() error = %v, want nil", err)
	}
	if !ok || newUID != 1 {
		t.Errorf("Move() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}

	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	assertFolderMessageUIDs(t, srv, "Archive", []uint32{1})
	assertNeverSent(t, srv, "EXPUNGE", "UID MOVE", "MOVE")
}

// TestMove_WithMove_SingleUIDMove: a server with MOVE gets one UID MOVE and
// none of the fallback commands; the other \Deleted message is untouched.
func TestMove_WithMove_SingleUIDMove(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withFolders(moveFallbackFolders()))

	dest, err := s.Move(ctx, "INBOX", 2, 0, "Archive")
	newUID, ok := dest.UID, dest.Known
	if err != nil {
		t.Fatalf("Move() error = %v, want nil", err)
	}
	if !ok || newUID != 1 {
		t.Errorf("Move() = (newUID=%d, ok=%v), want (newUID=1, ok=true)", newUID, ok)
	}
	assertFolderMessageUIDs(t, srv, "INBOX", []uint32{1})
	assertFolderMessageUIDs(t, srv, "Archive", []uint32{1})
	if got := srv.CountCommand("UID MOVE"); got != 1 {
		t.Errorf("UID MOVE count = %d, want 1", got)
	}
	assertNeverSent(t, srv, "UID COPY", "COPY", "UID STORE", "STORE", "UID EXPUNGE", "EXPUNGE")
}
