// Command admin-api is the admin app as a service of its own: setup, domains, mailboxes, brands,
// settings, DNS and certificates, and the operator's commands. Auth is auth-api, which answers
// what is asked of it here, and the webmail is webmail-api, on the same database; each hears what the others
// change.
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/admin/server/adminapp"
	"github.com/eigenpost/webmail/admin/server/setup"
	"github.com/eigenpost/webmail/core/server/api"
	"github.com/eigenpost/webmail/core/server/app"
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
	var state *setup.Service
	s := app.New(slog.New(slog.NewJSONHandler(os.Stdout, nil)), app.Parts{Admin: true}, func(s *app.Server) { state = adminapp.Open(s) })
	if s.DBPool != nil {
		adminapp.Mount(s, state, api.SetupLogin(s.PassToAuth()))
	}
	s.Serve()
}
