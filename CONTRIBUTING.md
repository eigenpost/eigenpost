# Contributing

How the installer is tested and released. Why it is built the way it is: [docs/design.md](docs/design.md).

## Test

`make test` runs the install end to end on a simulated internet in containers, then tears it down. The
simulation has a DNS server, Let's Encrypt's test CA (Pebble), a mail client (`test/client`, a small Go program the test builds), and three fresh servers:
`example.com`, the install under test, and `example.org`, someone else's mail server, installed
unattended with `--admin`; the third gets the webmail alone.

It checks, in order:

- **Install:** both installs finish; one's zone files are imported into DNS, the other publishes its own through
  a fake Cloudflare (`--dns cloudflare`) and leaves the zone's other records alone; every host gets a
  certificate and serves the right app.
- **Sites:** a web server already on the server's loopback keeps working through `--forward` (right
  `Host`, the visitor's address in `X-Forwarded-For`) and a `--redirect` keeps the path. Sites on the mail
  host, an admin host or a port the mail server uses, and non-HTTP URLs, are refused before anything is written.
- **Setup:** the printed link refuses without its code, then creates the first administrator, the sign-in
  rules and a second admin host on another domain, which get certificates; the code then answers 404.
- **Admin:** the administrator adds a mailbox through the admin API; its person is refused on the admin
  hosts and signs in to the webmail.
- **Mail:** both directions, with DKIM, SPF and DMARC passing; a filter files a message at delivery
  without a new-mail event for the inbox; a forward keeps its DKIM signature; an auto-reply goes out once
  for two messages.
- **The webmail alone:** `--webmail-only` installs no mail server, gets its own certificates, is set up with a
  mailbox on `example.org`, reads and sends; it runs again, goes behind another web server (`--own-proxy`) and
  comes back with `--rollback`.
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
images, then upgrades it to this version, takes it back with `--rollback` and upgrades it again.

It needs the three Eigenpost images built from the webmail repository's current branch (`make webmail-images
WEBMAIL_SRC=../webmail`) and Eigenpost's mox (`make mox-image MOX_SRC=../mox`).

`make test-pinned` runs the same test with the images `images/Dockerfile` pins, pulled as published.
CI runs it on every pull request, every push to `main` and once a week, and `main`'s protection requires
it. The pins sit in a Dockerfile that nothing builds, so Dependabot opens a pull request when a newer
image is published, and the test runs on it first.

The simulated network is `SIM_NET` (first three octets, default `203.0.113`), in compose project
`SIM_PROJECT` (default `eigenpost-sim`), with its files in `test/work/<project>`. If Docker already has a
network on that range, pick another (`SIM_NET=198.51.100 make test`). Two runs can go side by side with a
different `SIM_NET` and `SIM_PROJECT` each.

`make lint` runs shellcheck.

## Releases

A version tag `vMAJOR.MINOR.PATCH` on a commit of `main` publishes a release
(`.github/workflows/release.yml`): shellcheck once more, then the release with `eigenpost-server.tar.gz`
(the same files under a name that stays the same, so the latest has a stable address), `release.json` (its
version, images and checksum, and from which version it upgrades by itself) and notes naming the pinned images.

The version is the installer's own, not any image's, since one release pins several:

- **MAJOR** when an upgrade needs the operator to do something by hand first;
- **MINOR** for new pins or features;
- **PATCH** for fixes.

Every release's notes say how to upgrade to it: run the new installer, or the steps to take by hand.

A bad release is marked broken in its notes and followed by a fixed one. Releases and published images
are never changed or removed.
