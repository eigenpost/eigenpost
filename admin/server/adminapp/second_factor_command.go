package adminapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/auth"
	"github.com/jackc/pgx/v5/pgxpool"
)

// runResetSecondFactorCommand runs `reset-second-factor <address>`: the way back
// in for an administrator who lost their second factor and its recovery codes,
// with nobody left who can reset it in the admin app.
func runResetSecondFactorCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: reset-second-factor <address>")
		return 2
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cfg, err := app.LoadOperatorConfig(logger, os.Getenv("EIGENPOST_CONFIG"))
	if err != nil {
		fmt.Fprintf(stderr, "invalid operator configuration: %v\n", err)
		return 1
	}
	bundled, err := app.NewBundled(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	var atServer func(ctx context.Context, address string) error
	if bundled != nil {
		atServer = bundled.Mox.ResetFactors
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	err = withKeysDatabase(ctx, func(pool *pgxpool.Pool, _ app.Keyrings) error {
		return resetSecondFactor(ctx, auth.NewPostgresStore(pool), atServer, args[0])
	})
	switch {
	case errors.Is(err, auth.ErrUserNotFound):
		fmt.Fprintf(stderr, "nobody signs in as %s\n", args[0])
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s has no second factor now and is signed out everywhere; an administrator sets a new one up at the next sign-in\n", args[0])
	return 0
}

// resetSecondFactor removes the second factor of who signs in as address, at the
// bundled mail server (atServer) or Eigenpost's own, and ends their sessions.
func resetSecondFactor(ctx context.Context, store auth.Store, atServer func(ctx context.Context, address string) error, address string) error {
	user, err := store.FindUserBySignInAddress(ctx, strings.ToLower(strings.TrimSpace(address)))
	if err != nil {
		return err
	}
	account, err := store.GetMailAccount(ctx, user.ID, user.PrimaryAccountID)
	if err != nil {
		return err
	}
	if account.SignsInWithTokens() && atServer != nil {
		if err := atServer(ctx, account.IMAPUsername); err != nil {
			return err
		}
	}
	return errors.Join(store.DeleteTwoFactorCredential(ctx, user.ID), store.DeleteSessionsForUser(ctx, user.ID))
}
