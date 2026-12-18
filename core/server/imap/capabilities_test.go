package imap

import (
	"context"
	"strings"
	"testing"
	"time"
)

// hasCapabilityFold reports whether caps contains name using a
// case-insensitive match, since IMAP capability tokens are matched
// case-insensitively per RFC 3501.
func hasCapabilityFold(caps map[string]bool, name string) bool {
	for got := range caps {
		if strings.EqualFold(got, name) {
			return true
		}
	}
	return false
}

// TestListMessages_CondstorePresent_NoError proves the mirror-image case:
// against a fake server that DOES advertise CONDSTORE, ListMessages must
// also succeed with correct results. Combined with the absent-case test
// above, this shows the public API contract (ListMessages(ctx, folder,
// window) ([]MessageSummary, error)) behaves identically from the caller's
// perspective regardless of which internal fetch path is selected — the
// degradation is meant to be invisible to callers except as a possible
// performance difference (CHANGEDSINCE fetches are a server-side
// optimization, not a behavior change), so this black-box test
// cannot and should not assert which path was taken.
func TestListMessages_CondstorePresent_NoError(t *testing.T) {
	t.Parallel()
	messages := []fakeMessage{
		{UID: 2, Subject: "newer", Body: "newer-body", Flags: []string{`\Seen`}},
		{UID: 1, Subject: "older", Body: "older-body"},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, s := connectFakeSession(t, ctx,
		withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "IDLE", "UIDPLUS", "MOVE", "CONDSTORE"}),
		withFolders([]fakeFolder{
			{
				Name:        "INBOX",
				Delimiter:   "/",
				Attributes:  []string{`\HasNoChildren`},
				UIDValidity: 1,
				Exists:      uint32(len(messages)),
				Messages:    messages,
			},
		}),
	)

	caps, err := s.Capabilities(ctx)
	if err != nil {
		t.Fatalf("Capabilities() error = %v, want nil", err)
	}
	if !hasCapabilityFold(caps, "CONDSTORE") {
		t.Fatalf("Capabilities() = %v, want CONDSTORE present for this test's premise", caps)
	}

	got, _, err := s.ListMessages(ctx, "INBOX", FetchWindow{})
	if err != nil {
		t.Fatalf("ListMessages() error = %v, want nil", err)
	}
	if len(got) != len(messages) {
		t.Fatalf("ListMessages() returned %d messages, want %d\n got: %+v", len(got), len(messages), got)
	}
}
