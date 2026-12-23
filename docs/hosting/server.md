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
curl -fsSL https://github.com/eigenpost/eigenpost/releases/latest/download/install.sh | sh
```

It asks nothing and prints a link, `https://<the server's address>/setup?code=…`. Open it:

1. **Services:** the full mail server.
2. **Names:** your mail domain; the usual host names are filled in.
3. **Addresses:** the records those names need. Set them at your DNS host, or give setup your DNS provider's token
   and it does. It goes on once they lead to the server.
4. **Install:** a few minutes. The page then moves to the admin app's address, for the first administrator's mailbox
   and password and who can sign in. The admin app takes setup's place.

Then set the mail records: the domain's DNS page in the admin app lists them, or publishes them with that token.
Lost the link? `eigenpost status` shows it until setup is done.

The certificate for the server's bare address comes from Let's Encrypt, over port 80. Where there can't be one, on a
private network or behind another web server, the install prints an `ssh` command and a `localhost` link instead.

**Without a browser,** `eigenpost setup` asks the same in the terminal. The two can take over from each other at any
step. With its [options](https://github.com/eigenpost/eigenpost/blob/main/installer/README.md#options) it asks nothing,
for a script or [an AI agent](agents.md).

`eigenpost status` says what is left to do outside the server: DNS records, certificates, port 25, reverse DNS.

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
eigenpost setup --forward webmail.example.net=http://127.0.0.1:8888 \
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

**Upgrade to …** under Settings › Updates in the admin app, or `eigenpost upgrade` on the server, brings the newest
version and restarts; everything generated stays, the sites among them. A failed upgrade undoes itself, and
`eigenpost rollback` takes back one that went through. A new major version comes only with `eigenpost upgrade`, which
asks first. An Eigenpost from before 1.0 doesn't upgrade: [To 1.0](upgrading.md#to-10).

## Limits

- mox is not yet 1.0.
- Everything runs on one server.

[How the install is built, and why](https://github.com/eigenpost/eigenpost/blob/main/installer/docs/design.md).
