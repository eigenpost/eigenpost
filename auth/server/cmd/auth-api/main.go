// Command auth-api is auth as a service of its own: signing in and out, sessions, second factors, recovery,
// and the mail accounts and preferences people add. People never reach it themselves: webmail-api and admin-api
// pass on what they ask of it. It alone makes access tokens; the others check them.
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/auth/server/authapp"
	"github.com/eigenpost/webmail/core/server/app"
)

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] == "migrate" {
			os.Exit(app.RunMigrateCommand(os.Args[2:], os.Stdout, os.Stderr))
		}
		fmt.Fprintln(os.Stderr, "usage: auth-api [migrate]")
		os.Exit(2)
	}
	s := app.New(slog.New(slog.NewJSONHandler(os.Stdout, nil)), app.Parts{Auth: true}, nil)
	if s.DBPool != nil {
		authapp.Mount(s)
	}
	s.Serve()
}
