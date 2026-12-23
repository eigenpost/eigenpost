package upgrade

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/activity"
)

type memLog struct{ entries []activity.Entry }

func (m *memLog) ListAdminActivity(context.Context, activity.Filter, int64, int) ([]activity.Entry, error) {
	out := slices.Clone(m.entries)
	slices.Reverse(out)
	return out, nil
}

func (m *memLog) RecordAdminActivity(_ context.Context, userID, action, target string) error {
	m.entries = append(m.entries, activity.Entry{UserID: userID, Action: action, Target: target, At: time.Now()})
	return nil
}

// newService is a service whose status answers are given in turn, the last again and again.
func newService(t *testing.T, answers ...string) *Service {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int64
	web := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(answers[min(int(n.Add(1))-1, len(answers)-1)]))
	})}
	go func() { _ = web.Serve(l) }()
	t.Cleanup(func() { _ = web.Close() })
	s := New(socket)
	s.every = time.Millisecond
	return s
}

func operation(state, to string, started time.Time) string {
	return `{"version":"1.0.0","operation":{"kind":"upgrade","from":"1.0.0","to":"` + to + `","state":"` + state + `","started":"` + started.UTC().Format(time.RFC3339) + `"}}`
}

func TestKeepOutcome(t *testing.T) {
	now := time.Now()
	for name, tc := range map[string]struct {
		answers []string
		want    string
	}{
		"done after it ran":          {[]string{operation("running", "1.0.1", now), operation("done", "1.0.1", now)}, ActionDone},
		"failed":                     {[]string{operation("failed", "1.0.1", now)}, ActionFailed},
		"an earlier try of the same": {[]string{operation("failed", "1.0.1", now.Add(-time.Hour))}, ActionStart},
		"another version's":          {[]string{operation("done", "1.0.2", now)}, ActionStart},
		"none":                       {[]string{`{"version":"1.0.0"}`}, ActionStart},
	} {
		t.Run(name, func(t *testing.T) {
			log := &memLog{}
			_ = log.RecordAdminActivity(t.Context(), "alice", ActionStart, "1.0.1")
			s := newService(t, tc.answers...)
			s.KeepOutcome(t.Context(), log, slog.New(slog.DiscardHandler))
			last := log.entries[len(log.entries)-1]
			if last.Action != tc.want || last.UserID != "alice" || last.Target != "1.0.1" {
				t.Fatalf("last entry %+v, want %s", last, tc.want)
			}
			// Once its end is written, a restart writes nothing more.
			if tc.want != ActionStart {
				entries := len(log.entries)
				s.KeepOutcome(t.Context(), log, slog.New(slog.DiscardHandler))
				if len(log.entries) != entries {
					t.Errorf("written twice: %+v", log.entries)
				}
			}
		})
	}
}

func TestStatus_NoService(t *testing.T) {
	if _, err := New(filepath.Join(t.TempDir(), "none")).Status(t.Context(), true); !errors.Is(err, ErrNoService) {
		t.Errorf("error %v, want ErrNoService", err)
	}
}
