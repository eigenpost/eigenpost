package imap

import (
	"testing"

	"github.com/eigenpost/eigenpost/core/server/imap/imaptest"
)

// A server may answer STATUS of the selected folder from what the
// connection saw at SELECT (Outlook does): the unread counts must not stay
// where they were when the folder was last opened on that connection.
func TestStatusCounts_SelectedFolderReadElsewhere(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, imaptest.WithFrozenStatus(), imaptest.WithCapabilities([]string{"IMAP4rev1", "UNSELECT"}),
		withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Body: "a"}, fakeMessage{UID: 2, Body: "b"})}))
	defer srv.Close()
	s, ctx := connectFake(t, srv)

	counts := map[string]func() (uint32, error){
		"FolderCounts": func() (uint32, error) {
			c, err := s.FolderCounts(ctx, "INBOX")
			return c.Unseen, err
		},
		"FolderStatus": func() (uint32, error) {
			_, unseen, err := s.FolderStatus(ctx, "INBOX")
			return unseen, err
		},
		"ListFolders": func() (uint32, error) {
			folders, _, err := s.ListFolders(ctx)
			if err != nil {
				return 0, err
			}
			return folders[0].Unseen, nil
		},
	}
	for name, read := range counts {
		srv.SetFlagsFromOutside("INBOX", 1, nil)
		s.ResetSelection()
		if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
			t.Fatalf("%s: select: %v", name, err)
		}
		// As the pool does before it lends the session again.
		s.ResetSelection()
		srv.SetFlagsFromOutside("INBOX", 1, []string{`\Seen`})
		if unseen, err := read(); err != nil || unseen != 1 {
			t.Errorf("%s: unseen = %d, %v; want 1 once the other message was read elsewhere", name, unseen, err)
		}
		// Leaving the folder must not confuse the next read of it.
		if _, err := s.selectFolder(ctx, "INBOX"); err != nil {
			t.Errorf("%s: select after the count: %v", name, err)
		}
	}
}
