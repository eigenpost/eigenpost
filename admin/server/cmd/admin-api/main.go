// Command admin-api is the admin app as a service of its own: domains, mailboxes, brands,
// settings, DNS and certificates, and the operator's commands. Auth is auth-api, which answers
// what is asked of it here, and the webmail is webmail-api, on the same database; each hears what the others
// change.
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/eigenpost/eigenpost/admin/server/adminapp"
	"github.com/eigenpost/eigenpost/core/server/app"
)

func main() {
	if len(os.Args) > 1 {
		status, ok := adminapp.RunCommand(os.Args[1:])
		if !ok {
			fmt.Fprintln(os.Stderr, "usage: admin-api [config|keys|migrate|invite|invites|dns|import] ...")
			os.Exit(2)
		}
		os.Exit(status)
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	app.AwaitSetup(logger)
	s := app.New(logger, app.Admin, adminapp.Open)
	if s.DBPool != nil {
		s.PassToAuth()
		adminapp.Mount(s)
	}
	s.Serve()
}
