package app

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/eigenpost/webmail/core/server/secrets"
)

func TestLoadTokens(t *testing.T) {
	t.Setenv(secrets.DataDirEnvVar, t.TempDir())
	if checks, err := loadTokens(slog.Default(), Parts{Webmail: true}); err != nil || checks.PublicKey() != nil {
		t.Fatalf("before auth started: %v", err)
	}
	first, err := loadTokens(slog.Default(), Parts{Auth: true})
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(tokenKeyPath()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key's file: %v, %v", info, err)
	}
	again, err := loadTokens(slog.Default(), Parts{Auth: true})
	if err != nil || !bytes.Equal(first.PublicKey(), again.PublicKey()) {
		t.Errorf("a restart changed the key: %v", err)
	}
	for _, other := range []Parts{{Webmail: true}, {Admin: true}} {
		if _, err := loadTokens(slog.Default(), other); err == nil || !strings.Contains(err.Error(), "must not") {
			t.Errorf("%+v with auth's key: %v, want a refusal", other, err)
		}
	}
	if err := os.WriteFile(tokenKeyPath(), []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokens(slog.Default(), Parts{Auth: true}); err == nil || strings.Contains(err.Error(), "not a key") {
		t.Errorf("a broken key: %v, want an error that doesn't show it", err)
	}
}
