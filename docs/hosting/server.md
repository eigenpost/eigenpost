# Eigenpost with its own mail server

The rest of these pages put Eigenpost in front of a mail server you already run. This one is for
starting from nothing: one script installs the mail server too, and the admin app manages it.

The script comes with every [release](https://github.com/eigenpost/eigenpost/releases/latest), as
`eigenpost-server.tar.gz`. It installs:

- [Eigenpost's mox](https://github.com/eigenpost/mox), the mail server: SMTP, IMAP, DKIM, SPF, DMARC, MTA-STS, and HTTPS
  certificates over ACME;
- the webmail, at `https://<mail host>`, and the admin app, at `https://admin.<domain>`, both served through mox;
- auth, which both sign in through, and Postgres.

## What you need

- **A Linux server with a public address,** and Docker or rootful Podman.
- **A domain you control,** for the mail and the mail host (`mail.<domain>` by default).
- **Outgoing port 25 open.** Many hosting providers block it on new accounts or ask you to request it;
  without it, mail to other servers waits.
- **Reverse DNS** of the server's address set to the mail host, at your server provider.

## Install

As root, on the server:

```sh
curl -fLO https://github.com/eigenpost/eigenpost/releases/latest/download/eigenpost-server.tar.gz
tar -xzf eigenpost-server.tar.gz
cd eigenpost-server
sh install.sh
```

It asks for the mail domain, the mail host (`mail.<domain>` by default) and the admin app's host
(`admin.<domain>` by default), checks port 25 and
reverse DNS and says what it found, then prints the DNS records to set and a setup link,
`https://<admin host>/setup?code=…`. Set the records at your DNS provider; certificates follow within a
minute of them resolving.

Open the link. Setup asks for the first administrator's mailbox and password and who the server is for, then the
admin app takes its place. The code works for that one setup; running the install again prints the current one.

For an unattended install, `--admin alice@example.com` names the first administrator instead: the
install prints that mailbox's one-time password, the admin app answers at `admin.<domain>` (or the
`--admin-host` names) and there is no browser setup.

Administrators sign in to the admin app at its addresses. More are added there, under **Settings**: any names, on
any domain, each with its certificate once its record points at the server. It also has:

- **Domains:** add more, with each domain's records split into type, name and value, and the server's
  checks of what's set.
- **Mailboxes:** add with a password or by invitation, reset passwords, disable, delete.
- **Addresses:** extra addresses for a mailbox, and aliases.
- **Brand:** name, logo and colour per domain.
- **External accounts:** people use their existing Google and Microsoft accounts ([Providers](providers.md)).

A domain added there signs in at once. People set up their own filters and auto-reply in the webmail.

Incoming mail can be protected with DANE: the install gives mox fixed host keys, and once a domain is
DNSSEC-signed at its DNS host its records include TLSA records for the mail host, so sending servers can
check they reach this server. Until then the domain's DNS tab says DANE needs DNSSEC first. The keys are
never replaced by the install; see [Upgrading](upgrading.md#to-017-dane-and-update-notices) for replacing one.

## Web sites already on the server

mox owns ports 80 and 443, so web sites the server already serves move into mox's web server. Name them
at install time, each as many times as needed:

```sh
sh install.sh --forward webmail.example.net=http://127.0.0.1:8888 \
              --redirect www.example.com=https://example.org/
```

- `--forward host=URL` forwards the host to a web server, usually on the server's loopback. It sees
  the original `Host` and the client's address in `X-Forwarded-For`.
- `--redirect host=URL` redirects: to `https://host/` keeping the path, or to one page when the URL has
  a path.

Each host gets its certificate through mox and its record among the printed ones. The mail host and the
admin app's hosts can't be sites. The list is kept in `sites.conf` in the install folder; a re-run keeps
it and adds the hosts it is given.

Moving from a server with a reverse proxy (Caddy, nginx): give each host it forwards as a `--forward` to
the same local address, each host it redirects as a `--redirect`, stop the proxy, then install. Files it
served directly need a small web server on loopback first.

## Upgrade

Run `install.sh` again from a newer release. It asks nothing, updates the pinned versions and restarts;
everything it generated stays, the sites among them, and once setup is finished it prints no code.

## Limits

- mox is not yet 1.0.
- Everything runs on one server.

[How the install is built, and why](https://github.com/eigenpost/eigenpost/blob/main/installer/docs/design.md).
