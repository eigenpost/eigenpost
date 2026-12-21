package app

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/eigenpost/eigenpost/core/server/config"
)

// SetupNeeded reports whether a new install still has to be set up in the
// browser: it was begun and isn't done, or nobody has signed in yet. An
// administrator named outright (EIGENPOST_BOOTSTRAP_ADMIN_EMAIL), as an
// unattended install names one, skips it.
func SetupNeeded(ctx context.Context) (bool, error) {
	if _, err := config.NormalizeAddress(os.Getenv("EIGENPOST_BOOTSTRAP_ADMIN_EMAIL")); err == nil {
		return false, nil
	}
	conn, err := pgx.Connect(ctx, os.Getenv("EIGENPOST_DATABASE_URL"))
	if err != nil {
		return false, err
	}
	defer func() {
		if err := conn.Close(ctx); err != nil {
			slog.Default().Warn("setup: closing the database connection", "error", err)
		}
	}()
	var needed bool
	err = conn.QueryRow(ctx, `SELECT coalesce((SELECT step <> 'done' FROM setup_state WHERE id = 1), NOT EXISTS (SELECT 1 FROM users))`).Scan(&needed)
	return needed, err
}

// AwaitSetup holds the admin app back while setup, a service of its own that
// answers at the admin app's address, is still to finish.
func AwaitSetup(logger *slog.Logger) {
	for waiting := false; ; time.Sleep(time.Second) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		needed, err := SetupNeeded(ctx)
		cancel()
		if err != nil {
			// Starting without a database says what is wrong with it.
			logger.Warn("could not ask whether setup is done", "error", err)
			return
		}
		if !needed {
			return
		}
		if !waiting {
			waiting = true
			logger.Info("waiting for setup, which the setup service shows at this address until it is done")
		}
	}
}
