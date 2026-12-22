package host

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// Socket is where the service listens. Only the containers given its folder reach it.
const Socket = "/run/eigenpost/eigenpost.sock"

// containerGroup is the group Eigenpost's containers run as (distroless nonroot).
const containerGroup = 65532

// server is the root service: it answers what the install runs and could upgrade to, and upgrades it. It
// takes no version, address, path or command from who asks, so the worst a caller can do is upgrade.
type server struct {
	host   *Host
	logger *slog.Logger
	// upgraded is called once an upgrade went through, for the service to start again as the new version.
	upgraded func()
	work     sync.WaitGroup
}

type statusAnswer struct {
	Version   string     `json:"version"`
	Newest    *newest    `json:"newest"`
	Operation *Operation `json:"operation"`
}

type newest struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	// Automatic is false for a version that needs steps by hand, which the service won't upgrade to.
	Automatic bool `json:"automatic"`
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/status", s.status)
	mux.HandleFunc("POST /v1/upgrade", s.upgrade)
	return mux
}

func (s *server) status(w http.ResponseWriter, r *http.Request) {
	version, err := s.host.Version()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "status_failed", err)
		return
	}
	op, err := s.host.LastOperation()
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "status_failed", err)
		return
	}
	answer := statusAnswer{Version: version, Operation: op}
	// Asked of GitHub only when wanted: progress is read every few seconds.
	if r.URL.Query().Has("newest") {
		rel, err := s.host.Upgradable(r.Context())
		var major *MajorError
		switch {
		case errors.Is(err, ErrNewest):
		case errors.As(err, &major):
			answer.Newest = &newest{Version: major.Release.Version, Notes: major.Release.Notes}
		case err != nil:
			s.fail(w, http.StatusBadGateway, "newest_unknown", err)
			return
		default:
			answer.Newest = &newest{Version: rel.Version, Notes: rel.Notes, Automatic: true}
		}
	}
	s.answer(w, http.StatusOK, answer)
}

func (s *server) upgrade(w http.ResponseWriter, r *http.Request) {
	release, err := s.host.Lock()
	if errors.Is(err, ErrBusy) {
		s.fail(w, http.StatusConflict, "busy", err)
		return
	}
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "upgrade_failed", err)
		return
	}
	rel, err := s.host.Upgradable(r.Context())
	if err != nil {
		release()
		var major *MajorError
		switch {
		case errors.Is(err, ErrNewest):
			s.fail(w, http.StatusConflict, "newest", err)
		case errors.As(err, &major):
			s.fail(w, http.StatusConflict, "major", err)
		default:
			s.fail(w, http.StatusBadGateway, "newest_unknown", err)
		}
		return
	}
	s.work.Go(func() {
		s.logger.Info("upgrading", "to", rel.Version)
		// Not the request's context: the upgrade outlives who asked, the admin app restarting among them.
		err := s.host.Upgrade(context.WithoutCancel(r.Context()), rel, os.Stdout)
		release()
		if err != nil {
			s.logger.Error("the upgrade failed", "to", rel.Version, "error", err)
			return
		}
		s.logger.Info("upgraded", "to", rel.Version)
		s.upgraded()
	})
	s.answer(w, http.StatusAccepted, map[string]string{"version": rel.Version})
}

func (s *server) answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.logger.Warn("could not answer", "error", err)
	}
}

func (s *server) fail(w http.ResponseWriter, status int, code string, err error) {
	if status >= http.StatusInternalServerError {
		s.logger.Error("request failed", "code", code, "error", err)
	}
	s.answer(w, status, map[string]string{"error": code, "message": err.Error()})
}

// Serve runs the service until ctx ends or an upgrade went through; a running upgrade is finished first.
func Serve(ctx context.Context, h *Host, logger *slog.Logger) error {
	release, err := h.Lock()
	if err == nil {
		err = h.CloseInterrupted()
		release()
	}
	// Busy is a command at work, whose operation really is running.
	if err != nil && !errors.Is(err, ErrBusy) {
		return err
	}
	if err := os.Remove(Socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", Socket)
	if err != nil {
		return err
	}
	if err := errors.Join(os.Chown(Socket, 0, containerGroup), os.Chmod(Socket, 0o660)); err != nil {
		return errors.Join(err, listener.Close())
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{host: h, logger: logger, upgraded: stop}
	web := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- web.Serve(listener) }()
	logger.Info("eigenpost service listening", "socket", Socket)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	// Answers still being written go out first; an upgrade then ends in its own time.
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = web.Shutdown(closing)
	s.work.Wait()
	return err
}
