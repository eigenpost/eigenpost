package imap

import (
	"context"
	"testing"
	"time"
)

func TestSession_MetadataAvailable(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, without := connectFakeSession(t, ctx)
	if ok, err := without.MetadataAvailable(ctx); err != nil || ok {
		t.Errorf("default server: MetadataAvailable = %v, %v; want false, nil", ok, err)
	}
	_, with := connectFakeSession(t, ctx, withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "metadata"}))
	if ok, err := with.MetadataAvailable(ctx); err != nil || !ok {
		t.Errorf("METADATA server: MetadataAvailable = %v, %v; want true, nil", ok, err)
	}
	if _, err := (&Session{}).MetadataAvailable(ctx); err == nil {
		t.Error("unconnected session: MetadataAvailable error = nil, want one")
	}
}

// TestSession_MetadataRoundTrip writes a multi-line value (sent as a
// literal), reads it back, and removes it.
func TestSession_MetadataRoundTrip(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv, s := connectFakeSession(t, ctx, withCapabilities([]string{"IMAP4rev1", "AUTH=PLAIN", "METADATA"}))
	const entry = "/private/vendor/example/list"

	if _, ok, err := s.GetMetadata(ctx, entry); err != nil || ok {
		t.Fatalf("GetMetadata before any set = ok %v, %v; want false, nil", ok, err)
	}

	want := "alice@example.com\nbob@example.org"
	if err := s.SetMetadata(ctx, entry, []byte(want)); err != nil {
		t.Fatalf("SetMetadata: %v", err)
	}
	if got, ok := srv.Metadata(entry); !ok || string(got) != want {
		t.Fatalf("server holds %q (ok %v), want %q", got, ok, want)
	}
	got, ok, err := s.GetMetadata(ctx, entry)
	if err != nil || !ok || string(got) != want {
		t.Fatalf("GetMetadata = %q, %v, %v; want %q, true, nil", got, ok, err, want)
	}

	if err := s.SetMetadata(ctx, entry, nil); err != nil {
		t.Fatalf("SetMetadata(nil): %v", err)
	}
	if _, ok, err := s.GetMetadata(ctx, entry); err != nil || ok {
		t.Fatalf("GetMetadata after removal = ok %v, %v; want false, nil", ok, err)
	}
}
