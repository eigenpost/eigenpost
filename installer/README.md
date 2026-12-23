# The Eigenpost installer

One script that turns a fresh Linux server into a mail server with Eigenpost's webmail: the
[mox](https://github.com/eigenpost/mox) mail server, the webmail and admin app, their database, and HTTPS. Your
mail is somewhere else already? It also installs [the webmail alone](#only-the-webmail).

## What you need

- A Linux server with a public IP address, and root access.
- Docker with the compose plugin (2.20.2 or newer), or rootful Podman with compose.
- A domain whose DNS you control.
- Outgoing port 25 open. Many hosting providers block it; ask yours to open it.
- Reverse DNS (PTR) for the server's address set to the mail host, for example `mail.example.com`. Your
  hosting provider sets this.
- Ports 80 and 443 free: mox serves the web itself. If a web server already runs there, see
  [Web sites already on the server](#web-sites-already-on-the-server).

## Install

As root, on the server:

```sh
curl -fsSL https://github.com/eigenpost/eigenpost/releases/latest/download/install.sh | sh
```

It downloads the latest release, checks it, puts the `eigenpost` command on the server and prints a link,
`https://<the server's address>/setup?code=…`. Everything is decided there, in the browser:

1. **Services:** a full mail server, or [only the webmail](#only-the-webmail).
2. **Names:** the mail domain, and the names of the mail server and the admin app.
3. **Addresses:** the records those names need, set by you or with your DNS provider's token.
4. **Install.** The page then moves to the admin app's address and asks for the first administrator and who can
   sign in.

After setup the webmail is at `https://<mail host>` and the admin app at `https://<admin host>`; its DNS page has the
mail records left to set. The command looks after the server from then on: `eigenpost status`, `upgrade`, `rollback`;
`eigenpost help` lists them all. Lost the link? `eigenpost status` shows it until setup is done.

The server needs port 80 open for the certificate of its bare address. Where there can't be one, on a private network
or behind another web server, the install prints an `ssh` command and a `localhost` link instead.

### Without a browser

`eigenpost setup` asks the same in the terminal, up to who can sign in, and ends with what is left to do. It and the
browser can take over from each other at any step.

With [options](#options) it asks only what they leave open, and with `--yes` or `--json` nothing at all: a missing
answer is named instead. They also go on the install line, after `sh -s --`:

```sh
curl -fsSL https://github.com/eigenpost/eigenpost/releases/latest/download/install.sh | sh -s -- \
  --yes --json --domain example.com --admin alice@example.com --sign-in domains
```

While the names don't lead to the server it lists the records to set and stops; run the same command again and it goes
on. Without the administrator's password it ends with a link where they choose it.
[For AI agents](https://github.com/eigenpost/eigenpost/blob/main/docs/hosting/agents.md) has the JSON and the exit
statuses.

Without internet on the server, or to read everything first: download `eigenpost-server.tar.gz` from the
[latest release](https://github.com/eigenpost/eigenpost/releases/latest), unpack it there and run `sh install.sh` in it.

### Only the webmail

For mail that stays where it is, on another mail server or at Gmail, choose it as the service, in the browser or in
`eigenpost setup`; as an option it is `--services webmail`.

It takes a host for the webmail and one for the admin app. The domain, mail host, port 25 and reverse DNS above
don't apply; only ports 80 and 443 need to be open. The setup link asks where the mail is and for the first
administrator, who signs in with an existing mailbox and its password (at Gmail, an app password).

The install brings its own HTTPS. If a web server already has ports 80 and 443, setup in the browser leaves them
alone, as does `--own-proxy` without one, and shows what to pass on: the webmail's host to `127.0.0.1:8090` and the admin
app's to `127.0.0.1:8091`.

Upgrading and going back work as below. The admin app's pages that manage a mail server are there but disabled.
An admin host added later needs `eigenpost setup --admin-host <host>` too, for its certificate.

### Without the admin app

Once setup is finished, `eigenpost remove admin` takes the admin app off the server, and
`eigenpost add admin` brings it back with everything set in it. People keep using the webmail meanwhile,
but nothing checks for new versions, renews certificates proved through DNS or clears old records.

### Firewall

If a firewall sits in front of the server, open:

| Port | For |
|---|---|
| 25 | incoming mail |
| 80, 443 | the web and certificates |
| 465 | sending from mail apps |
| 993 | IMAP for mail apps |
| 4190 | filters from mail apps (ManageSieve) |

### Options

`eigenpost setup` takes these, and so does the install line after `sh -s --`.

| Option | Does |
|---|---|
| `--services` | `mail`, a full mail server, or `webmail`, [only the webmail](#only-the-webmail) |
| `--domain`, `--mail-host`, `--webmail-host`, `--admin-host` | the names; repeat `--admin-host` for more addresses of the admin app |
| `--admin`, `--sign-in` | the first administrator's address, and who can sign in: `domains` or `anyone` |
| `--imap`, `--smtp` | only the webmail: the mail server, when it can't be found by the administrator's domain |
| `--dns PROVIDER` | set the DNS records through `cloudflare`, `hetzner`, `route53`, `digitalocean`, `desec` or `rfc2136`. A mail record already there with another value is listed, to fix in the admin app's domain health |
| `--replace-records` | with `--dns`: replace address records of the names above that lead elsewhere |
| `--skip-dns-check` | install before the names lead to the server, as when a proxy is in front of it |
| `--yes`, `--json` | never ask; the outcome as JSON |
| `--forward`, `--redirect` | keep other web sites working (below) |
| `--own-proxy` | a web server of yours does HTTPS ([only the webmail](#only-the-webmail)) |
| `--ip`, `--public-ip` | the addresses mox listens on, and the public one behind a one-to-one NAT |
| `--dir` | install somewhere other than `/opt/eigenpost` |

Secrets go in the environment, or in a file named by the same variable with `_FILE` after it:
`EIGENPOST_ADMIN_PASSWORD`, and `EIGENPOST_DNS_TOKEN` (an API token limited to DNS, Route 53's secret access key, or the
TSIG key). `route53` also takes `EIGENPOST_DNS_ACCESS_KEY_ID` and `EIGENPOST_DNS_REGION`, `rfc2136`
`EIGENPOST_DNS_SERVER`, `EIGENPOST_DNS_KEY_NAME` and `EIGENPOST_DNS_KEY_ALGORITHM`.

`eigenpost setup --help` lists them all.

## Web sites already on the server

mox takes ports 80 and 443, so other sites on the server are served through it. Name each one when you
install, or later:

```sh
eigenpost setup --forward blog.example.com=http://127.0.0.1:8888 \
                --redirect www.example.com=https://example.org/
```

- `--forward host=URL` passes requests to a web server, usually one on `127.0.0.1`. It receives the
  original `Host`, the visitor's address in `X-Forwarded-For`, and websockets.
- `--redirect host=URL` redirects. A bare `https://other.example/` keeps the path; a URL with a path
  sends every request to that page.

Each site gets a certificate and its DNS record in the printed list. The sites are kept in `sites.conf`
in the install folder; to remove one, delete its line there and its `site-<host>` handler in
`mox/config/domains.conf`.

**Replacing Caddy, nginx or Traefik:** before installing, note every host your proxy serves. Republish
each service on `127.0.0.1` and add a `--forward` for it, add a `--redirect` for each redirect, and put
static sites behind a small file server on `127.0.0.1`. Then stop the proxy and run the install. Services
that trusted the proxy's address for `X-Forwarded-For` should now trust `127.0.0.1`.

## Upgrade

```sh
eigenpost upgrade
```

It keeps your settings and sites, brings the new versions and restarts. Before a new major version (2.0 after 1.x) it
links the release notes and asks whether to go on; otherwise it asks nothing.

An Eigenpost from before 1.0 doesn't upgrade:
[move to a new install](https://github.com/eigenpost/eigenpost/blob/main/docs/hosting/upgrading.md#to-10).

**Safety net.** Before changing anything, the upgrade saves a snapshot in `backups/` in the install
folder: settings, the database and a verified backup of the mail. It keeps the last three. If the
upgrade fails, or the server doesn't come back up within two minutes, it restores the snapshot by itself
and says why.

**Going back later.** If an upgrade looked fine but wasn't:

```sh
eigenpost rollback
```

This restores the last snapshot. Mail received and changes made since the upgrade are not in the
restored server. Nothing is deleted: they stay in `backups/replaced-<time>/` and a renamed copy of the
database.

## Good to know

- `eigenpost status` checks the DNS records, certificates, port 25 and reverse DNS, and says where each is fixed. Mail to other servers waits until
  port 25 is open.
- mox sees every webmail sign-in as coming from the server itself, so its slowdown after failed
  sign-ins applies to everyone at once.
- Each run replaces `compose.yaml`. Put your own changes, such as another logging driver, in
  `compose.override.yaml` beside it: no run touches that file, and every run uses it.
- Something wrong? `docker compose -f /opt/eigenpost/compose.yaml logs` shows the mail server and the
  webmail.

## More

- [How it is built, and why](docs/design.md)
- [Testing it](https://github.com/eigenpost/eigenpost/blob/main/installer/docs/testing.md), and [how it is released](https://github.com/eigenpost/eigenpost/blob/main/CONTRIBUTING.md#releases)
