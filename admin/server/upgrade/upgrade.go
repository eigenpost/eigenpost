// Package upgrade has the root service on the server upgrade Eigenpost, and writes how each upgrade an
// administrator started ended to the activity log: the upgrade restarts the admin app halfway.
package upgrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/eigenpost/eigenpost/admin/server/activity"
	"github.com/eigenpost/eigenpost/core/server/hostservice"
)

// The activity log's actions, each with the version as its target.
const (
	ActionStart  = "upgrade.start"
	ActionDone   = "upgrade.done"
	ActionFailed = "upgrade.failed"
)

// Release is one the server could upgrade to.
type Release struct {
	Version string `json:"version"`
	// Notes is the release's page.
	Notes string `json:"notes"`
	// Automatic is false for one that has to be brought on the server by hand.
	Automatic bool `json:"automatic"`
}

// Operation is the server's last install, upgrade or rollback.
type Operation struct {
	Kind string `json:"kind"`
	From string `json:"from"`
	To   string `json:"to"`
	// State is running, done or failed.
	State   string     `json:"state"`
	Step    string     `json:"step"`
	Error   string     `json:"error"`
	Started time.Time  `json:"started"`
	Ended   *time.Time `json:"ended"`
}

// Status is what the server runs, what it could upgrade to and what it did last.
type Status struct {
	Version   string     `json:"version"`
	Newest    *Release   `json:"newest"`
	Operation *Operation `json:"operation"`
}

// ErrNoService means this server has no root service: it is upgraded by hand.
var ErrNoService = errors.New("upgrade: no Eigenpost service on this server")

// RefusedError is the service's refusal: busy, newest, major or newest_unknown.
type RefusedError struct{ Code, Message string }

func (e *RefusedError) Error() string { return "upgrade: " + e.Code + ": " + e.Message }

// Service is the root service.
type Service struct {
	client *http.Client
	// seen is set once the service answered: after that it is only away while it starts again.
	seen atomic.Bool
	// every is how often a running upgrade is looked at.
	every time.Duration
}

// New is the service at socket.
func New(socket string) *Service {
	return &Service{client: hostservice.Client(socket), every: 5 * time.Second}
}

// Status asks the service; with newest it asks GitHub for the newest release, *RefusedError when that fails.
func (s *Service) Status(ctx context.Context, newest bool) (Status, error) {
	path := "/v1/status"
	if newest {
		path += "?newest"
	}
	var status Status
	return status, s.ask(ctx, http.MethodGet, path, &status)
}

// Start starts the upgrade to the newest release and returns its version.
func (s *Service) Start(ctx context.Context) (string, error) {
	var started struct {
		Version string `json:"version"`
	}
	return started.Version, s.ask(ctx, http.MethodPost, "/v1/upgrade", &started)
}

// restart is how long the service may be away after an upgrade, which it ends by starting again.
const restart = 10 * time.Second

func (s *Service) ask(ctx context.Context, method, path string, into any) error {
	deadline := time.Now().Add(restart)
	for {
		err := s.askOnce(ctx, method, path, into)
		if !errors.Is(err, ErrNoService) || !s.seen.Load() || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Service) askOnce(ctx context.Context, method, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, "http://eigenpost"+path, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	var dial *net.OpError
	if errors.As(err, &dial) && dial.Op == "dial" {
		return ErrNoService
	}
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	s.seen.Store(true)
	if resp.StatusCode >= http.StatusBadRequest {
		var refused struct{ Error, Message string }
		if err := json.NewDecoder(resp.Body).Decode(&refused); err != nil {
			return fmt.Errorf("upgrade: the service answered %s: %w", resp.Status, err)
		}
		return &RefusedError{Code: refused.Error, Message: refused.Message}
	}
	if err := json.NewDecoder(resp.Body).Decode(into); err != nil {
		return fmt.Errorf("upgrade: reading the service's answer: %w", err)
	}
	return nil
}

// Log is the activity log.
type Log interface {
	ListAdminActivity(ctx context.Context, filter activity.Filter, before int64, limit int) ([]activity.Entry, error)
	RecordAdminActivity(ctx context.Context, userID, action, target string) error
}

// giveUp is how long after its start an upgrade's end is still waited for.
const giveUp = time.Hour

// KeepOutcome waits for the upgrade the log says was started, if its end isn't there yet, and writes it down in
// the name of who started it. Call it when the app starts and after each Start.
func (s *Service) KeepOutcome(ctx context.Context, log Log, logger *slog.Logger) {
	for {
		started, err := unfinished(ctx, log)
		if err != nil {
			logger.Error("could not read the activity log for an upgrade", "error", err)
			return
		}
		if started == nil || time.Since(started.At) > giveUp {
			return
		}
		status, err := s.Status(ctx, false)
		if err != nil {
			logger.Warn("could not ask how the upgrade goes", "to", started.Target, "error", err)
		} else if op := status.Operation; op == nil || op.State != "running" {
			// The log's clock is the database's, on the same machine: a minute covers the order of the two.
			if op == nil || op.Kind != "upgrade" || op.To != started.Target || op.Started.Before(started.At.Add(-time.Minute)) {
				return
			}
			action := ActionDone
			if op.State != "done" {
				action = ActionFailed
			}
			if err := log.RecordAdminActivity(ctx, started.UserID, action, started.Target); err != nil {
				logger.Error("could not write how the upgrade ended to the activity log", "to", started.Target, "error", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.every):
		}
	}
}

// unfinished is the last upgrade in the log when its end isn't in it; nil otherwise. The newest page is
// enough: an upgrade lasts minutes.
func unfinished(ctx context.Context, log Log) (*activity.Entry, error) {
	entries, err := log.ListAdminActivity(ctx, activity.Filter{}, 0, 100)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Action == ActionStart {
			return &e, nil
		}
		if strings.HasPrefix(e.Action, "upgrade.") {
			return nil, nil
		}
	}
	return nil, nil
}
