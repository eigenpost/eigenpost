// Command installer-api is a new install's browser setup. It runs on every start of an install, as the
// database's migrations do, and ends at once when setup is done. Until then it stands in for the admin
// app: at its address, with its keys and its user of the database.
package main

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/installer/server/setup"
	"github.com/eigenpost/eigenpost/installer/server/setupapp"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	needed, err := app.SetupNeeded(ctx)
	cancel()
	if err != nil {
		logger.Error("could not ask whether setup is done", "error", err)
		os.Exit(1)
	}
	if !needed {
		logger.Info("setup is done")
		return
	}
	var state *setup.Service
	s := app.New(logger, app.Admin, func(s *app.Server) { state = setupapp.Open(s) })
	if state == nil {
		os.Exit(1) // New said why there is no database
	}
	setupapp.Mount(s, state)
	s.Serve()
	if state.Needed() {
		os.Exit(1) // stopped half-way: a restart policy brings it back
	}
}
