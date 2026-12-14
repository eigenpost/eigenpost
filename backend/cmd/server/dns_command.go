package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eigenpost/webmail/backend/internal/dnspub"
	"github.com/eigenpost/webmail/backend/internal/publicaddr"
	"github.com/eigenpost/webmail/backend/internal/secrets"
	"github.com/eigenpost/webmail/backend/internal/settings"
)

const dnsUsage = `usage:
  eigenpost dns publish   publish every missing DNS record through the DNS provider and list each record's state
`

// runDNSCommand runs `eigenpost dns ...` on the server, as the installer
// does at its end, and returns the exit status.
func runDNSCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] != "publish" {
		fmt.Fprint(stderr, dnsUsage)
		return 2
	}
	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	cfg, err := loadOperatorConfig(logger, os.Getenv("EIGENPOST_CONFIG"))
	if err != nil {
		fmt.Fprintf(stderr, "invalid operator configuration: %v\n", err)
		return 1
	}
	bundled, err := newBundled(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if bundled == nil {
		fmt.Fprintln(stderr, "no bundled mail server in the operator configuration")
		return 1
	}
	keyring, err := secrets.FromEnv()
	if err != nil {
		fmt.Fprintf(stderr, "could not load the keyset: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	dbURL := os.Getenv("EIGENPOST_DATABASE_URL")
	if dbURL == "" {
		fmt.Fprintln(stderr, "EIGENPOST_DATABASE_URL is not set")
		return 1
	}
	pool, err := pgxpool.New(ctx, dbURL)
	if err == nil {
		err = pool.Ping(ctx)
	}
	if err != nil {
		fmt.Fprintf(stderr, "could not reach the database: %v\n", err)
		return 1
	}
	defer pool.Close()
	// The admin app's provider and token apply here as in the server.
	store := settings.NewStore(cfg, keyring)
	if err := store.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		fmt.Fprintf(stderr, "could not read the admin app's settings: %v\n", err)
		return 1
	}
	addresses := publicaddr.New(bundled.listening(), logger)
	return dnsPublishCommand(ctx, dnsPublisher(cfg, store, bundled.server(), addresses.Get), stdout, stderr)
}

// dnsPublishCommand publishes every missing record and prints one line per
// record with its state, what was found for a wrong one. It fails when
// anything couldn't be published.
func dnsPublishCommand(ctx context.Context, pub *dnspub.Publisher, stdout, stderr io.Writer) int {
	groups, err := pub.PublishAll(ctx)
	if errors.Is(err, dnspub.ErrNoProvider) {
		fmt.Fprintln(stderr, "no DNS provider: set dns in the operator file and the token in EIGENPOST_DNS_TOKEN")
		return 1
	}
	failed := err != nil
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
	}
	for _, g := range groups {
		for _, r := range g.Status.Records {
			line := fmt.Sprintf("%-9s %s %s %s", r.State, r.Name, r.Type, r.Value)
			if len(r.Found) > 0 {
				line += "  (found: " + strings.Join(r.Found, ", ") + ")"
			}
			fmt.Fprintln(stdout, line)
		}
		if g.Err != nil {
			failed = true
			name := g.Name
			if name == "" {
				name = "hosts"
			}
			fmt.Fprintf(stderr, "%s: %v\n", name, g.Err)
		}
	}
	if failed {
		return 1
	}
	return 0
}
