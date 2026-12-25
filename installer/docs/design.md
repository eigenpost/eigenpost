# How the Eigenpost server is built, and why

The decisions behind the install, for whoever changes it. Operators need only the [README](../README.md).

## Three pieces on the server

- `install.sh` is what the one-line install runs. It downloads the release, checks it against `release.json`, and
  starts the `eigenpost` command in it. It decides nothing else.
- The `eigenpost` command (`server/cmd/eigenpost`) keeps the release under `/usr/local/lib/eigenpost/<version>`, with
  `current` and `previous` as links, so one step changes the version of everything. The same program is the root
  service, `eigenpost serve`, for the admin app: it listens on a socket only Eigenpost's containers can be given,
  and takes no version, address, path or command from who asks. The worst a taken-over admin app can do with it is
  upgrade; the page below can have it install, once, on a server with nothing on it, and every answer is checked
  again on this side. The admin app has its folder mounted; setup's own service, the webmail and auth don't. An
  administrator verifies again before each upgrade, and the admin app, restarted by it, writes how it ended to its
  activity log.
- `engine.sh` does the work on the install, below. Only the command runs it, one at a time.

An upgrade by the service ends with the service leaving, for systemd to start the new version's. Stopped during an
upgrade, it finishes that first. A new major version is never the service's to bring: `eigenpost upgrade` links its
notes and asks. An install from before 1.0 is refused; nothing here knows its layout.

## mox serves the web itself; no Caddy

mox owns ports 80 and 443, gets its certificates over ACME itself, and its web server forwards every
request for the mail host to the webmail on `127.0.0.1:8090` and for the admin hosts to the admin app on
`127.0.0.1:8091` (one `WebHandlers` entry per host in `domains.conf`). mox gets each handler's host its certificate at the
first request, so an admin host on any domain needs only its DNS record.
mox already needs 443 for its own ACME validation, MTA-STS and autoconfig, so a second server in front
would have to hand those back to it. mox's forwarder keeps the `Host` header, sets `X-Forwarded-For`,
flushes after every write (the webmail's live event stream) and forwards websockets. ACME, MTA-STS and
autoconfig paths are answered by mox before the forward and don't clash with the webmail's. mox's own
webmail and account pages are kept off the public listener, so the sites are Eigenpost's alone. That
drops Caddy from the bundle.

## Other web sites as mox handlers

A server that gets Eigenpost often already serves web sites on 80 and 443. Rather than a second proxy in
front of mox, each becomes a handler named `site-<host>` in mox's web server: a `WebForward` or a
`WebRedirect`. Redirects are handlers rather than mox's `WebDomainRedirects`, because mox hands its web
server's settings out without those, so the admin app's save of its hosts would drop them. mox gets
each host its certificate like the admin hosts'.
`sites.conf` is the install's list, so a re-run knows them after mox or the admin app rewrote
`domains.conf`; the install compares each site's entry with what `domains.conf` holds and rewrites only
the ones that differ, keeping the file's owner so mox can still read it.

## Everything on the host's network

mox needs the machine's real addresses: the address a message arrives from decides SPF and spam checks,
and outgoing mail must leave from the address in the SPF record. On the host's network the services and
Postgres can then listen on loopback alone, so nothing but mox faces the internet, no host firewall
stands between them (a bridge network would need rules on hosts with a default-deny firewall), and no
subnet needs choosing. Postgres takes `127.0.0.1:5432`, the webmail `8090`, the admin app `8091` and auth `8092`;
a fresh server has none of them in use.

## mox's private side is loopback only

mox has two listeners. `public`, on the server's addresses: SMTP 25, submission 465, IMAPS 993,
ManageSieve 4190 with STARTTLS, and the web on 80 and 443. `internal`, on `127.0.0.1` only: plain IMAP
143, submission 587 and ManageSieve 4190 for the webmail, and the admin and account interfaces and the
identity service on 1080. The admin interface is never on a public address. mox
answers its admin interface only to its own host name, `localhost` or an address, so the services'
containers map the mail host's name to `127.0.0.1` (`extra_hosts`) and reach mox as
`http://<mail host>:1080/admin/`. Plain IMAP and submission never leave the machine, and they work
before the first certificate arrives.

## The webmail signs in with tokens

The webmail is the client `eigenpost-webmail` of mox's identity service: `mox.conf` has the
secret's hash and `.env` the secret, `EIGENPOST_IDENTITY_CLIENT_SECRET`. The webmail trades a person's
password for tokens once and keeps no password. Passkeys need the client's `Origins` in `mox.conf` too,
which the install doesn't set.

The webmail reaches mox in plain on loopback. The pinned mox takes tokens there, from the machine itself
only: the listener must allow passwords without TLS and both ends of the connection be loopback.
Connections from other machines need TLS. The install turns the service on at mox, asks mox on each of
the webmail's ports whether it offers the tokens' sign-in (`XOAUTH2`), and tells the webmail of it only
once all of them do: the operator file must never name a client mox doesn't know. If one doesn't,
`mox.conf` goes back as it was and the install stops.

TLS on `internal` is no way around that: mox keeps the names it may get certificates for per ACME account,
each listener using it sets them anew, and `internal` would leave the mail host as the only one. Admin
hosts, sites, `mta-sts` and `autoconfig` would get no certificate.

## mox configured from templates, not `quickstart`

`quickstart` checks the real internet (DNSSEC resolver, port 25 to a big provider, domain age) and failed
in a container. The install writes `mox.conf` and `domains.conf` itself, shaped like quickstart's and
like the dashboard's domains: two RSA DKIM keys from `mox dkim genrsa` (one signs, one is a spare),
DMARC and TLS reports to the domain's `postmaster@` account, MTA-STS in enforce mode.

## Fixed host keys for DANE

The public listener names two host keys, RSA 2048 and ECDSA P-256 (`HostPrivateKeyFiles`, files in
`mox/config/hostkeys/`), from `mox config ensureacmehostprivatekeys`. mox requests its certificates with
them, so the TLSA records `mox config dnsrecords` lists stay right across renewals. An install from before
them gets them on its next run; where mox has a certificate already, the command takes that certificate's
key, so records published from then on match the certificate in use. mox lists the TLSA records only for a
DNSSEC-signed domain. The install never replaces the keys: a new key needs its new TLSA record published,
and the old one's TTL passed, before mox uses it.

## Three services, each with its own secrets

`auth` (signing in, sessions, people), `webmail` and `admin` are one image each, at one version: the bundle's
`VERSION`, which names them. The webmail and the admin app pass on what is asked of auth. A service gets only what it needs, so a break-in at the webmail,
which shows mail from strangers, doesn't open the server:

| | auth | webmail | admin |
|---|---|---|---|
| `keys/` (stored passwords and tokens) | read | read | write |
| `admin-keys/` (the DNS token's key, mox's admin password, the setup code) | | | write |
| `auth-keys/` (what signs access tokens) | write | | |
| `EIGENPOST_MASTER_KEY`, `EIGENPOST_DNS_TOKEN` | | | yes |
| its own database user, made by `migrate` | yes | yes | yes |
| a key at the mail server that sets passwords and changes second factors | yes | | makes it |
| a key there that reads domains and accounts | | yes | makes it |

The webmail does see what is typed into it. Someone who controls it can catch an administrator's password and code as
they sign in there and use them at once, so an administrator signs in to the admin app at its own address.

A fourth, `setup`, stands in for the admin app until a new install is set up, with what the admin app gets.

The database owner's password goes to `migrate` alone. All run as user 65532, so the folders a container is
given, not file modes, keep them apart.

## The webmail alone

`--webmail-only` installs everything but mox and its resolver. Which parts run is `COMPOSE_PROFILES` in `.env`:
`mail` (mox and the resolver), `proxy` (Caddy, which does the HTTPS mox does otherwise), or neither with
`--own-proxy`. The folder `mail/` holds the mail server's share of `engine.sh`, read only when the
install has one. Such an install has `EIGENPOST_WEBMAIL_HOST` in `.env` where others have the mail host, and
that is how a re-run knows it. `Caddyfile` is the bundle's, written on every run from the hosts in `.env`; the
certificates are in `caddy/`, outside the snapshots, since Caddy gets new ones by itself.

## Adding and removing a part

Only the admin app comes and goes (`--add`, `--remove`): its profile `admin` is in `COMPOSE_PROFILES` or not, and
an ordinary run follows, snapshot included. Auth and the webmail are what an install is. A mail server can't be
added to a webmail-only install, or taken off: that would move people's mail. The admin app can't go before setup
is finished, since nothing would be left to finish it. The admin app's image stays, since
`migrate` and the one-off tools run from it. Beside mox its hosts answer with an error while it is off.

## The admin password

One random password in two forms: the admin app reads it in plain from `admin-keys/mox-admin-password`, and
mox reads its bcrypt hash, written by `mox setadminpassword`.

## The first pages, before anything is installed

The install line without options starts one container, `eigenpost-setup`: the installer image with `preinstall`,
unprivileged and read-only, given the service's socket and a folder of its own (`/var/lib/eigenpost/setup`). It asks
what to run and the names, looks their records up at the domain's own name servers (a resolver would remember
"no such name"), sets them with a DNS provider's token when given one, and asks the service to install.

A DNS token may be typed there, so the page is never on plain HTTP over the network. It gets a certificate for the
server's address from Let's Encrypt (the `shortlived` profile, proved on port 80). Where that can't work it listens on
`127.0.0.1:8093` alone, for an SSH tunnel. No password for a mailbox or an administrator is asked before the admin
app's address has its own certificate.

mox or Caddy needs the page's ports, so the engine removes the container right before it starts the services, and
leaves the same code for the setup at the admin app's address. The page left in the browser waits until that address
answers, and moves there.

## The first administrator, set up in the browser

The install names no administrator. The service `setup` (`server/`, `src/`) starts with the others, at the admin
app's address, `127.0.0.1:8091`. When there is no one yet it writes a one-time code to `admin-keys/setup-code` and
its log and serves the setup pages, and the admin app waits. When setup is done, or was never needed, it exits and
the admin app starts there; so does every later start. The two can't answer at once, and the admin app has no
setup code in it. The install prints the link with the code from that file, on the admin host, which an install
always has. Setup makes the first mailbox on mox.

Admin hosts added in the admin app go into mox's web server as copies of the install's forward for its admin
host. The admin app finds these handlers by name, so their names change only together with the admin app's.

## Setup without a browser

`eigenpost setup` (`server/terminal`) asks the same questions with the same rules: it checks the names and looks up the
records with the code of setup's first pages, starts the same install, then answers the setup API on `127.0.0.1:8091`
as the page would, with the code from the file. So nothing is decided twice, and it can go on where a browser stopped
or leave the rest to one. The link it ends with when it has no administrator's password carries the address and who can
sign in, which decide nothing without the code. The engine script asks nothing; its output is in
`/var/lib/eigenpost/setup.log`.

## Keys

The install makes the keyset (`keys/keyset.json`) and setup or the admin app the admin's (`admin-keys/admin-keyset.json`)
at its first start; both folders are writable for it so it can rotate them. `docker compose run --rm keys …` keeps working.

## What a re-run changes

Only the image lines of `.env` (the versions are the bundle's) and `compose.yaml` (the bundle's own
file), and, when `--admin-host` names a new host, the admin hosts in `.env`, `admin.hosts` in
`config/eigenpost.yaml` and a new handler in mox's `domains.conf`; the services then restart to read it.
Every other file is written only when it is missing: `.env`'s secrets, mox's configuration and
keys, the webmail's operator file. Admin hosts set in the admin app live in mox's `domains.conf` and the
database; a re-run reads them from `domains.conf` to print their records.

## Trusting a test CA

For the simulation, `EIGENPOST_ACME_DIRECTORY` points mox at Pebble and `EIGENPOST_EXTRA_CA` gives it
Pebble's roots, which mox adds to the system's (`TLS.CA` in `mox.conf`). mox then trusts Pebble for the
ACME directory, MTA-STS policies and SMTP to the other server. The webmail needs none of it: it talks
to mox in plain over loopback.

## mox with Sieve

The mox `images/Dockerfile` pins is Eigenpost's build of mox (`ghcr.io/eigenpost/mox`), published from the fork's
release tags. The install needs it: it always writes ManageSieve and CalDAV listeners and the
identity service, which upstream mox doesn't have. The webmail's `bundled.sieve` names the loopback
ManageSieve listener, and the webmail's filters and auto-reply run in mox at delivery.
