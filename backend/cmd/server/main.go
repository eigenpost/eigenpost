package main

import (
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/core/server/config"
)

func main() {
	// `eigenpost config ...` edits the operator configuration and exits;
	// anything else starts the server.
	if len(os.Args) > 1 && os.Args[1] == "config" {
		os.Exit(config.RunCommand(os.Args[2:], os.Stdout, os.Stderr, os.Getenv("EIGENPOST_CONFIG")))
	}
	// `server keys ...` manages the keyset for stored secrets, and exits.
	if len(os.Args) > 1 && os.Args[1] == "keys" {
		os.Exit(runKeysCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `server migrate` brings the database schema up to this version, and exits.
	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		os.Exit(runMigrateCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	// `eigenpost invite ...` runs on the server, for the operator, and exits.
	if len(os.Args) > 1 && isInviteCommand(os.Args[1]) {
		os.Exit(runInviteCommand(os.Args[1:], os.Stdout, os.Stderr))
	}
	// `eigenpost import ...` copies another server's mailboxes into the bundled
	// one, for a maintenance window, and exits.
	// `eigenpost dns publish` publishes the records through the DNS provider, as the installer's last step.
	if len(os.Args) > 1 && os.Args[1] == "dns" {
		os.Exit(runDNSCommand(os.Args[2:], os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "import" {
		os.Exit(runImportCommand(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}

	s := newServer(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if s.dbPool != nil {
		s.mountSignIn()
		s.mountAdmin()
		s.mountWebmail()
	}
	s.serve()
}
