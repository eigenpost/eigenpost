package imap

import (
	"context"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/webmail/backend/internal/imap/imaptest"
)

// stallCounter installs an OnStall handler on s and counts its calls.
func stallCounter(s *Session, after time.Duration) *atomic.Int32 {
	var n atomic.Int32
	s.OnStall(after, func() { n.Add(1) })
	return &n
}

func connectPlain(t *testing.T, srv *fakeIMAPServer) (*Session, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	s := &Session{}
	if err := s.Connect(ctx, testSessionConfig(srv.Addr())); err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	t.Cleanup(func() { s.Close(context.Background()) })
	return s, ctx
}

// TestOnStall_FiresOnceOnSilentCommand: a command the server never answers
// reports one stall after the stall interval, long before the command
// timeout, so the pool can probe the server early.
func TestOnStall_FiresOnceOnSilentCommand(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withHangCommand("LIST"))
	defer srv.Close()
	s, ctx := connectPlain(t, srv)
	stalls := stallCounter(s, 50*time.Millisecond)

	reqCtx, cancel := context.WithTimeout(ctx, 400*time.Millisecond)
	defer cancel()
	if _, _, err := s.ListFolders(reqCtx); err == nil {
		t.Fatal("ListFolders() on a silent server = nil, want an error")
	}
	if n := stalls.Load(); n != 1 {
		t.Fatalf("stalls = %d over 400ms of silence, want 1", n)
	}
}

// TestOnStall_QuietWhileCommandsProgress: a slow download that keeps
// arriving, with every gap shorter than the stall interval, reports none,
// and nothing is reported between commands.
func TestOnStall_QuietWhileCommandsProgress(t *testing.T) {
	t.Parallel()
	// 8-byte chunks 20 ms apart against a 500 ms stall interval: a loaded
	// machine can delay a chunk many times over without a gap reaching it.
	body := "Subject: fake\r\n\r\n" + strings.Repeat("A body that keeps arriving in small pieces.\r\n", 12)
	srv := newFakeIMAPServer(t, bodyFolder(body), imaptest.WithBodyChunkDelay(20*time.Millisecond))
	defer srv.Close()
	s, ctx := connectPlain(t, srv)
	const stallAfter = 500 * time.Millisecond
	stalls := stallCounter(s, stallAfter)

	start := time.Now()
	rc, _, err := s.FetchBodyPart(ctx, "INBOX", 7, 0, "")
	if err != nil {
		t.Fatalf("FetchBodyPart() error = %v", err)
	}
	defer rc.Close() // a failed read must not leave the session locked for s.Close
	if _, err := io.ReadAll(rc); err != nil {
		t.Fatalf("ReadAll() error = %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if d := time.Since(start); d < 2*stallAfter {
		t.Fatalf("download took %v; the test needs it well past the stall interval", d)
	}
	time.Sleep(stallAfter + 100*time.Millisecond) // between commands
	if n := stalls.Load(); n != 0 {
		t.Fatalf("stalls = %d for a progressing download and an idle gap, want 0", n)
	}
}

// TestOnStall_QuietWhileIdling: IDLE's wait for news is not a stalled
// command.
func TestOnStall_QuietWhileIdling(t *testing.T) {
	t.Parallel()
	srv := newFakeIMAPServer(t, withFolders([]fakeFolder{inboxWithMessages(fakeMessage{UID: 1, Body: "x"})}))
	defer srv.Close()
	s, ctx := connectWatching(t, srv)
	if _, _, err := s.FolderDelta(ctx, "INBOX", nil); err != nil {
		t.Fatal(err)
	}
	// IDLE's own round trips get the stall interval; the wait outlasts it.
	stalls := stallCounter(s, 500*time.Millisecond)

	if changed, err := s.WaitForChange(ctx, 1500*time.Millisecond); err != nil || changed {
		t.Fatalf("WaitForChange() = %v, %v; want false, nil", changed, err)
	}
	if n := stalls.Load(); n != 0 {
		t.Fatalf("stalls = %d while idling, want 0", n)
	}
}
