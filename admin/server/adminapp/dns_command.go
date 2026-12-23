package adminapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/dnspub"
	"github.com/eigenpost/eigenpost/core/server/publicaddr"
	"github.com/eigenpost/eigenpost/core/server/settings"
	"github.com/jackc/pgx/v5/pgxpool"
)

const dnsUsage = `usage:
  eigenpost dns publish                   publish every missing DNS record through the DNS provider and list each record's state
  eigenpost dns check                     list, as JSON, every DNS record the server needs and whether a plain lookup finds it
  eigenpost dns export [zone...] [-o dir] write <zone>.zone, a BIND zone file of the records the server needs, for each zone given, else all
`

// runDNSCommand runs `eigenpost dns ...` on the server, as the installer
// does at its end, and returns the exit status.
func runDNSCommand(args []string, stdout, stderr io.Writer) int {
	var zones []string
	dir := "."
	switch {
	case len(args) == 1 && (args[0] == "publish" || args[0] == "check"):
	case len(args) > 0 && args[0] == "export":
		for i := 1; i < len(args); i++ {
			switch {
			case args[i] == "-o" && i+1 < len(args):
				i++
				dir = args[i]
			case strings.HasPrefix(args[i], "-"):
				fmt.Fprint(stderr, dnsUsage)
				return 2
			default:
				zones = append(zones, args[i])
			}
		}
	default:
		fmt.Fprint(stderr, dnsUsage)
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
	if bundled == nil {
		fmt.Fprintln(stderr, "no bundled mail server in the operator configuration")
		return 1
	}
	keys, err := app.LoadKeyrings()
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
	store := settings.NewStore(cfg, keys.Webmail, keys.Admin)
	if err := store.Open(ctx, &settings.PostgresRows{Pool: pool}); err != nil {
		fmt.Fprintf(stderr, "could not read the admin app's settings: %v\n", err)
		return 1
	}
	addresses := publicaddr.New(listening(bundled), logger)
	pub := dnsPublisher(cfg, store, bundled.Server(), addresses.Get)
	if args[0] == "check" {
		return dnsCheckCommand(ctx, pub, stdout, stderr)
	}
	if args[0] == "export" {
		return dnsExportCommand(ctx, pub, zones, dir, stdout, stderr)
	}
	return dnsPublishCommand(ctx, pub, stdout, stderr)
}

// dnsCheckCommand prints each record's state as JSON, for the eigenpost command on the server.
func dnsCheckCommand(ctx context.Context, pub *dnspub.Publisher, stdout, stderr io.Writer) int {
	states, err := pub.States(ctx)
	if err == nil {
		err = json.NewEncoder(stdout).Encode(states)
	}
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	return 0
}

// dnsExportCommand writes <zone>.zone into dir for each of zones, every zone
// without any, and prints each file's path. A zone given that holds none of
// the server's records fails.
func dnsExportCommand(ctx context.Context, pub *dnspub.Publisher, zones []string, dir string, stdout, stderr io.Writer) int {
	files, err := pub.ZoneFiles(ctx, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	if len(zones) == 0 {
		zones = slices.Sorted(maps.Keys(files))
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	for _, z := range zones {
		z = strings.TrimSuffix(strings.ToLower(z), ".")
		data, ok := files[z]
		if !ok {
			fmt.Fprintf(stderr, "%s holds none of the server's DNS records\n", z)
			return 1
		}
		path := filepath.Join(dir, z+".zone")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, path)
	}
	return 0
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
