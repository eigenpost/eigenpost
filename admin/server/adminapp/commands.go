package adminapp

import (
	"os"

	"github.com/eigenpost/eigenpost/core/server/app"
	"github.com/eigenpost/eigenpost/core/server/config"
)

// RunCommand runs the operator's command args name and returns the exit status; false when they name none.
func RunCommand(args []string) (status int, ok bool) {
	switch {
	case args[0] == "config": // checks the operator configuration
		return config.RunCommand(args[1:], os.Stdout, os.Stderr, os.Getenv("EIGENPOST_CONFIG")), true
	case args[0] == "keys": // manages the keysets for stored secrets
		return runKeysCommand(args[1:], os.Stdout, os.Stderr), true
	case args[0] == "migrate": // brings the database schema up to this version
		return app.RunMigrateCommand(args[1:], os.Stdout, os.Stderr), true
	case isInviteCommand(args[0]):
		return runInviteCommand(args, os.Stdout, os.Stderr), true
	case args[0] == "reset-second-factor": // lets an administrator who lost theirs back in
		return runResetSecondFactorCommand(args[1:], os.Stdout, os.Stderr), true
	case args[0] == "dns": // publishes the records through the DNS provider, as the installer's last step
		return runDNSCommand(args[1:], os.Stdout, os.Stderr), true
	case args[0] == "import": // copies another server's mailboxes into the bundled one, in a maintenance window
		return runImportCommand(args[1:], os.Stdin, os.Stdout, os.Stderr), true
	}
	return 0, false
}
