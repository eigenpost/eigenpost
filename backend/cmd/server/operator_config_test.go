package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOperatorConfig(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name     string
		path     string
		wantErr  bool
		warnings []string
	}{
		// Without a file nothing is warned: the stored access rules decide who may sign in.
		{"no file warns nothing", "", false, nil},
		{"plain-HTTP management warned", write("manage.yaml", "servers:\n  - domains: [example.org]\n    imap: {host: stalwart, port: 143, tls: none}\n    smtp: {host: stalwart, port: 25, tls: none}\n    manage: {type: stalwart, url: \"http://stalwart:8080/jmap/\"}\n"), false, []string{"manage.url is not https"}},
		{"disabled limit warned", write("limits.yaml", "limits: {twoFactor: {attempts: 0}}\n"), false, []string{"limits.twoFactor is off"}},
		{"older lists warned, never refused", write("older.yaml", "signin: {allow: [\"@example.com\"]}\nexternalAccounts: {}\n"), false, []string{"signin: ignoring a setting this version no longer reads", "externalAccounts: ignoring a setting this version no longer reads"}},
		{"invalid file fails", write("bad.yaml", "limits: {signin: {attempts: -1}}\n"), true, nil},
		{"missing file fails", filepath.Join(dir, "missing.yaml"), true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&buf, nil))
			cfg, err := loadOperatorConfig(logger, tt.path)
			if tt.wantErr {
				if err == nil || cfg != nil {
					t.Fatalf("loadOperatorConfig = %v, %v; want an error", cfg, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("loadOperatorConfig: %v", err)
			}
			logs := buf.String()
			if got := strings.Count(logs, "level=WARN"); got != len(tt.warnings) {
				t.Errorf("%d warnings logged, want %d:\n%s", got, len(tt.warnings), logs)
			}
			for _, w := range tt.warnings {
				if !strings.Contains(logs, w) {
					t.Errorf("logs missing %q:\n%s", w, logs)
				}
			}
		})
	}
}
