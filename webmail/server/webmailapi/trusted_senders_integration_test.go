//go:build integration

package webmailapi

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/core/server/imap"
	"github.com/eigenpost/eigenpost/core/server/mailadmin/moxtest"
)

// TestTrustedSenders_MoxMetadata_Integration keeps trusted senders on the
// test network's mox: the entry another session reads is the list the store
// wrote, one lower-case address per line, and a fresh store (a second
// install) reads it back.
func TestTrustedSenders_MoxMetadata_Integration(t *testing.T) {
	user, pass := os.Getenv("EIGENPOST_TEST_MOX_USER"), os.Getenv("EIGENPOST_TEST_MOX_PASS")
	if user == "" || pass == "" {
		t.Skip("set EIGENPOST_TEST_MOX_USER and _PASS to run against mox (backend/compose.test.yaml)")
	}
	server := moxtest.Real(t)
	cfg := imap.SessionConfig{AccountID: "integration-trusted-senders", Host: server.Host, Port: server.IMAPPort, TLSMode: imap.TLSModeStartTLS, Username: user, Secret: pass}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	open := func(ctx context.Context, userID string) (AccountMetadata, error) {
		s := &imap.Session{}
		if err := s.Connect(ctx, cfg); err != nil {
			return nil, err
		}
		return s, nil
	}
	raw, err := open(ctx, "user-1")
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// Cleanups run last first: this one after clearEntry's below.
	t.Cleanup(func() {
		if err := raw.Close(context.Background()); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	if ok, err := raw.MetadataAvailable(ctx); err != nil || !ok {
		t.Fatalf("mox MetadataAvailable = %v, %v; want true", ok, err)
	}
	// The mailbox is this test's alone until it ends: start and end empty.
	clearEntry := func() {
		if err := raw.SetMetadata(context.Background(), TrustedSendersEntry, nil); err != nil {
			t.Errorf("clear entry: %v", err)
		}
	}
	clearEntry()
	t.Cleanup(clearEntry)

	// The table is the fallback; nothing may land there for a mox account.
	table := newMemTrustedSenders()
	s := NewMailServerTrustedSenders(table, open, nil)
	for _, a := range []string{"carol@example.org", "bob@example.com"} {
		if err := s.AddTrustedSender(ctx, "user-1", a); err != nil {
			t.Fatalf("add %s: %v", a, err)
		}
	}
	value, ok, err := raw.GetMetadata(ctx, TrustedSendersEntry)
	if err != nil || !ok || string(value) != "bob@example.com\ncarol@example.org" {
		t.Fatalf("entry = %q, %v, %v; want the two addresses, sorted", value, ok, err)
	}

	if l, _ := table.ListTrustedSenders(ctx, "user-1"); len(l) != 0 {
		t.Fatalf("table = %v, want nothing kept outside mox", l)
	}

	second := NewMailServerTrustedSenders(table, open, nil)
	if err := second.RemoveTrustedSender(ctx, "user-1", "bob@example.com"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	got, err := second.ListTrustedSenders(ctx, "user-1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var addresses []string
	for _, g := range got {
		addresses = append(addresses, g.Address)
	}
	if strings.Join(addresses, ",") != "carol@example.org" {
		t.Fatalf("second install lists %v, want [carol@example.org]", addresses)
	}
}
