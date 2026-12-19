package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/brand"
	"github.com/eigenpost/webmail/core/server/web"
)

// serve adds the pages, then answers until the process is told to stop, and shuts down in order.
func (s *Server) Serve() {
	defer s.stopJobs()

	addr := os.Getenv("EIGENPOST_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	// The frontend, registered last as the catch-all so every API route above wins: the built files
	// when EIGENPOST_WEB_DIR names them (the production image), or the Vite dev server when
	// EIGENPOST_DEV_FRONTEND names it (the dev stack).
	// The manifest and app icons depend on the address, so they are the brand's and not files of
	// the frontend; mounted here, neither the built files nor the dev proxy ever answers them.
	webDir, devFrontend := os.Getenv("EIGENPOST_WEB_DIR"), os.Getenv("EIGENPOST_DEV_FRONTEND")
	brandHandler := brand.Handler(s.Brands, webDir)
	s.Mux.Handle("GET /brand.js", brandHandler)
	s.Mux.Handle("GET /brand/logo/{hash}", brandHandler)
	s.Mux.Handle("GET /brand/icon/{hash}", brandHandler)
	s.Mux.Handle("GET /brand/favicon/{hash}", brandHandler)
	s.Mux.Handle("GET /manifest.webmanifest", brandHandler)
	s.Mux.Handle("GET /apple-touch-icon.png", brandHandler)
	var webmail, adminSite http.Handler
	var err error
	if s.Webmail {
		webmail, err = siteHandler(s.Logger, "the frontend", "EIGENPOST_WEB_DIR", "EIGENPOST_DEV_FRONTEND", webDir, devFrontend, s.pagePolicy...)
		if err != nil {
			s.Logger.Error("cannot serve the frontend", "error", err)
			os.Exit(1)
		}
	}
	// The admin app, on its own hosts: a session there is its own, since the
	// session cookie names no domain. The hosts can change in the admin app,
	// and setup shows it on every host, so it's served whenever it's built.
	if s.Admin {
		adminSite, err = siteHandler(s.Logger, "the admin app", "EIGENPOST_ADMIN_WEB_DIR", "EIGENPOST_DEV_ADMIN_FRONTEND",
			os.Getenv("EIGENPOST_ADMIN_WEB_DIR"), os.Getenv("EIGENPOST_DEV_ADMIN_FRONTEND"), s.pagePolicy...)
		if err != nil {
			s.Logger.Error("cannot serve the admin app", "error", err)
			os.Exit(1)
		}
	}
	if s.Admin && adminSite == nil && (len(s.OperatorConfig.AdminHosts()) > 0 || (s.SetupNeeded != nil && s.SetupNeeded())) {
		s.Logger.Warn("the admin app has hosts or setup to show, but neither EIGENPOST_ADMIN_WEB_DIR nor EIGENPOST_DEV_ADMIN_FRONTEND is set: it has no pages", "hosts", s.OperatorConfig.AdminHosts())
	}
	if webmail != nil || adminSite != nil {
		s.Mux.Handle("/", web.ByHost(s.AdminHere, adminSite, webmail))
	}

	// From here on, with everything that takes over a change in place.
	if s.Notices != nil {
		go s.Notices.Listen(s.Jobs)
	}

	srv := api.NewServer(addr, web.SecurityHeaders(api.WithClientAddress(s.OperatorConfig.TrustedProxies(), s.Mux)))

	if s.EndStreams != nil {
		// Live-event streams never finish by themselves, so Shutdown would
		// wait for them until it times out.
		srv.RegisterOnShutdown(s.EndStreams)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		s.Logger.Info("starting server", "addr", addr)
		serveErr <- srv.ListenAndServe()
	}()

	exitCode := 0
	select {
	case <-ctx.Done():
		s.Logger.Info("shutting down")
	case err := <-serveErr:
		if err != nil {
			s.Logger.Error("server error", "error", err)
			exitCode = 1
		}
	}

	s.stopJobs()
	// The scheduler stops first: sends in flight get a moment to finish,
	// while the hub and the pool they use are still up.
	if s.StopSending != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		s.StopSending(stopCtx)
		stopCancel()
	}
	// Stop accepting, cancel every in-flight request's context, then wait
	// (bounded) for the handlers to unwind.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		s.Logger.Error("graceful shutdown failed", "error", err)
		exitCode = 1
	}
	cancel()

	// Then the IMAP pool (LOGOUT on idle sessions; leased ones close as
	// they come back), then the database. Both always run before exiting.
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := s.IMAPPool.Close(closeCtx); err != nil {
		s.Logger.Warn("closing IMAP connections timed out", "error", err)
	}
	closeCancel()
	if s.SievePool != nil {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := s.SievePool.Close(closeCtx); err != nil {
			s.Logger.Warn("closing ManageSieve connections timed out", "error", err)
		}
		closeCancel()
	}
	if s.DBPool != nil {
		s.DBPool.Close()
	}

	if exitCode != 0 {
		stop()
		os.Exit(exitCode)
	}
}

// siteHandler serves one app's pages: its build from dir, or its dev server
// at dev; nil when neither is set. what, dirVar and devVar name it in logs
// and errors; opts set the built pages' policy.
func siteHandler(logger *slog.Logger, what, dirVar, devVar, dir, dev string, opts ...web.Option) (http.Handler, error) {
	switch {
	case dir != "" && dev != "":
		return nil, fmt.Errorf("%s and %s cannot both be set", dirVar, devVar)
	case dir != "":
		site, err := web.Handler(dir, opts...)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dirVar, err)
		}
		logger.Info("serving "+what, "dir", dir)
		return site, nil
	case dev != "":
		site, err := web.DevProxy(dev, logger)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", devVar, err)
		}
		logger.Info("proxying "+what, "target", dev)
		return site, nil
	}
	return nil, nil
}
