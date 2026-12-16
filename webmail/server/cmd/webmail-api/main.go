// Command webmail-api is where the webmail half will run as a service of its own: the mail, calendar,
// contacts, push and assistant routes. It can't yet: the halves still share one keyset and hear each
// other's changes (settings, brands, account choices) only inside one process, so backend/cmd/server
// runs both. Until then this command only says so.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "webmail-api: the webmail runs inside the eigenpost server (backend/cmd/server) for now; start that instead")
	os.Exit(2)
}
