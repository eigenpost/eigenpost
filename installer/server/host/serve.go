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

	"github.com/eigenpost/eigenpost/core/server/hostservice"
	"github.com/eigenpost/eigenpost/installer/server/answers"
)

// containerGroup is the group Eigenpost's containers run as (distroless nonroot).
const containerGroup = 65532

// server is the root service: it answers what the install runs and could upgrade to, upgrades it, and makes a
// new install from answers it checks itself. It takes no version, path, image or command from who asks, so on
// a server with an install the worst a caller can do is upgrade it.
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
	mux.HandleFunc("POST /v1/install", s.install)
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

// lock keeps everything else off the install; ok is false when it was refused and answered.
func (s *server) lock(w http.ResponseWriter) (release func(), ok bool) {
	release, err := s.host.Lock()
	if errors.Is(err, ErrBusy) {
		s.fail(w, http.StatusConflict, "busy", err)
		return nil, false
	}
	if err != nil {
		s.fail(w, http.StatusInternalServerError, "lock_failed", err)
		return nil, false
	}
	return release, true
}

// install is a new install, once: afterwards it is refused.
func (s *server) install(w http.ResponseWriter, r *http.Request) {
	var a answers.Answers
	body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	body.DisallowUnknownFields()
	if err := body.Decode(&a); err != nil {
		s.fail(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	if err := a.Check(); err != nil {
		s.fail(w, http.StatusBadRequest, "invalid_request", err)
		return
	}
	release, ok := s.lock(w)
	if !ok {
		return
	}
	if err := s.host.Installable(a); err != nil {
		release()
		if errors.Is(err, ErrInstalled) {
			s.fail(w, http.StatusConflict, "installed", err)
			return
		}
		s.fail(w, http.StatusInternalServerError, "install_failed", err)
		return
	}
	// Written down before the answer: whoever asked then sees it running, never an earlier try's end.
	if err := s.host.save(&Operation{Kind: "install", State: Running, Started: now()}); err != nil {
		release()
		s.fail(w, http.StatusInternalServerError, "install_failed", err)
		return
	}
	s.work.Go(func() {
		defer release()
		s.logger.Info("installing", "kind", a.Kind)
		if err := s.host.Install(a, os.Stdout); err != nil {
			s.logger.Error("the install failed", "error", err)
			return
		}
		s.logger.Info("installed")
	})
	s.answer(w, http.StatusAccepted, struct{}{})
}

func (s *server) upgrade(w http.ResponseWriter, r *http.Request) {
	release, ok := s.lock(w)
	if !ok {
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
	// Written down before the answer, as an install is.
	from, err := s.host.Version()
	if err == nil {
		err = s.host.save(&Operation{Kind: "upgrade", From: from, To: rel.Version, State: Running, Started: now()})
	}
	if err != nil {
		release()
		s.fail(w, http.StatusInternalServerError, "upgrade_failed", err)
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
	if err := os.Remove(hostservice.Socket); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	listener, err := net.Listen("unix", hostservice.Socket)
	if err != nil {
		return err
	}
	if err := errors.Join(os.Chown(hostservice.Socket, 0, containerGroup), os.Chmod(hostservice.Socket, 0o660)); err != nil {
		return errors.Join(err, listener.Close())
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{host: h, logger: logger, upgraded: stop}
	web := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- web.Serve(listener) }()
	logger.Info("eigenpost service listening", "socket", hostservice.Socket)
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
