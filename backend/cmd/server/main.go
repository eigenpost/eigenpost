// Command server runs the webmail and the admin app in one process, until webmail-api and admin-api
// replace it.
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/admin/server/adminapp"
	"github.com/eigenpost/webmail/admin/server/setup"
	"github.com/eigenpost/webmail/core/server/app"
	"github.com/eigenpost/webmail/webmail/server/webmailapp"
)

func main() {
	if len(os.Args) > 1 {
		status, ok := adminapp.RunCommand(os.Args[1:])
		if !ok {
			fmt.Fprintln(os.Stderr, "usage: server [config|keys|migrate|invite|invites|dns|import] ...")
			os.Exit(2)
		}
		os.Exit(status)
	}
	var state *setup.Service
	s := app.New(slog.New(slog.NewJSONHandler(os.Stdout, nil)), true, true, func(s *app.Server) { state = adminapp.Open(s) })
	if s.DBPool != nil {
		s.MountSignIn()
		adminapp.Mount(s, state)
		webmailapp.Mount(s)
	}
	s.Serve()
}
