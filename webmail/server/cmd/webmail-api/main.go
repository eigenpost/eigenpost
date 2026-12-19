// Command webmail-api is the webmail as a service of its own: mail, calendar, contacts, push and
// assistants. The admin app is admin-api, on the same database; each hears what the other changes.
package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/eigenpost/webmail/core/server/app"
	"github.com/eigenpost/webmail/webmail/server/webmailapp"
)

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] == "migrate" {
			os.Exit(app.RunMigrateCommand(os.Args[2:], os.Stdout, os.Stderr))
		}
		fmt.Fprintln(os.Stderr, "usage: webmail-api [migrate]")
		os.Exit(2)
	}
	s := app.New(slog.New(slog.NewJSONHandler(os.Stdout, nil)), false, true, nil)
	if s.DBPool != nil {
		s.MountSignIn()
		webmailapp.Mount(s)
	}
	s.Serve()
}
