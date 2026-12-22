# Testing the installer

`make images`, then `make test` here (or `make test-install` at the root), runs the install end to end on a simulated internet in containers, then tears it
down. The servers install the bundle a release publishes, made by `scripts/bundle.sh`. The simulation has a DNS server, Let's Encrypt's test CA (Pebble), a mail client (`test/client`, a small Go program the test builds), and three fresh servers:
`example.com`, the install under test, and `example.org`, someone else's mail server, installed
unattended with `--admin`; the third gets the webmail alone.

It checks, in order:

- **Install:** both installs finish; one's zone files are imported into DNS, the other publishes its own through
  a fake Cloudflare (`--dns cloudflare`) and leaves the zone's other records alone; every host gets a
  certificate and serves the right app.
- **Sites:** a web server already on the server's loopback keeps working through `--forward` (right
  `Host`, the visitor's address in `X-Forwarded-For`) and a `--redirect` keeps the path. Sites on the mail
  host, an admin host or a port the mail server uses, and non-HTTP URLs, are refused before anything is written.
- **Setup:** the printed link refuses without its code, then creates the first administrator and says who the
  server is for; then setup is gone, its code with it, and the admin app answers at its address.
- **Admin:** a second admin host on another domain gets its certificate; the administrator adds a mailbox through the admin API; its person is refused on the admin
  hosts and signs in to the webmail.
- **Mail:** both directions, with DKIM, SPF and DMARC passing; a filter files a message at delivery
  without a new-mail event for the inbox; a forward keeps its DKIM signature; an auto-reply goes out once
  for two messages.
- **The webmail alone:** `--webmail-only` installs no mail server, gets its own certificates, is set up with a
  mailbox on `example.org`, reads and sends; it runs again, goes behind another web server (`--own-proxy`) and
  comes back with `rollback`. This server is installed with the one line and kept with the `eigenpost` command.
- **The command and its service:** a download with a wrong checksum is refused and leaves nothing; `eigenpost
  upgrade` brings the next version and `rollback` the one before; the root service upgrades for a container of
  Eigenpost's and answers no other user.
- **Parts:** `--remove admin` takes the admin app off and leaves the webmail working, with and without a mail
  server; `--add admin` brings it back as it was.
- **Upgrade:** a re-run keeps every generated file and the people and mail.
- **Rollback:** an upgrade whose services break the database and never start undoes itself; an upgrade
  that went through comes back with `--rollback`.
- **Certificates by DNS:** the unattended server's administrator orders `*.example.org`; it is proved
  through the fake Cloudflare and mox serves it.
- **Re-runs:** the unattended server adds an admin host and changes its sites, keeping its DNS provider and
  publishing the new records; its person stays signed in.
- **Services:** auth, the webmail and the admin app each get only their own secrets.
- **Secrets:** neither the mail server's admin password, the webmail's secret nor the DNS token shows in a log.

`PREVIOUS=<folder>`, an earlier release's bundle, first installs the unattended server with that one and its
images, then adds the `eigenpost` command, upgrades to this version with `--major`, takes it back and upgrades it again.

It needs the four Eigenpost images, `eigenpost-<service>:dev`, which `make images` builds from this checkout.
Eigenpost's mox is the published one `images/Dockerfile` pins; `MOX_IMAGE` names another. The pins sit in a
Dockerfile that nothing builds, so Dependabot opens a pull request when a newer image is published. GitHub runs
the test on every pull request.

The simulated network is `SIM_NET` (first three octets, default `203.0.113`), in compose project
`SIM_PROJECT` (default `eigenpost-sim`), with its files in `test/work/<project>`. If Docker already has a
network on that range, pick another (`SIM_NET=198.51.100 make test`). Two runs can go side by side with a
different `SIM_NET` and `SIM_PROJECT` each.

`make lint` runs shellcheck.
