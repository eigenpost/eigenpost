# Eigenpost

Mail of your own, on your own server. Install the whole system, mail server included, or only the webmail for
the mail accounts people already have, on any IMAP server, Gmail and Outlook included. Free software under the
AGPL.

- **Webmail and calendar**, on any screen. One install serves several domains, each with its own name, logo and
  colours. AI assistants can read your mail and draft replies; you send.
- **Admin app** for domains, mailboxes and who may sign in, with DNS records and certificates kept up through
  your DNS provider.
- **Mail server**: [Eigenpost's mox](https://github.com/eigenpost/mox), when you want one.

[The installer](installer/README.md) sets it up with one script.

<p>
  <img src="docs/images/desktop-light.png" alt="The inbox with a conversation open, a second message and a reply tiled beside it" width="100%">
</p>

**[eigenpost.github.io](https://eigenpost.github.io)** · [Documentation](https://eigenpost.github.io/docs/) ·
[Install](https://eigenpost.github.io/docs/hosting/install/) · [User's guide](https://eigenpost.github.io/docs/guide/)

## What's in here

| Folder | |
|---|---|
| `webmail/` | The webmail: its React app, and its Go service in `webmail/server/` |
| `admin/` | The admin app, the same way |
| `installer/` | The install script, and first-time setup in the browser, the same way |
| `auth/` | The authentication service both apps use |
| `core/` | What they share, in Go and TypeScript |
| `docs/` | The [documentation](https://eigenpost.github.io/docs/) |

Each service has an image of its own; they share one Postgres database.

## Develop

With Docker, no Go, Node or Postgres needed:

```sh
make up      # database, mail, the services and their pages, with hot reload
make seed    # sample folders and mail
```

Open http://localhost:8080. Work ships in releases: open pull requests into the current `release/X.Y`
branch, not `main`. [Contributing](CONTRIBUTING.md) has the branches, checks and conventions, and the
[architecture notes](docs/architecture.md) say how each part works.

## Security

Please report vulnerabilities privately, as [SECURITY.md](SECURITY.md) describes.

## License

[GNU Affero General Public License v3.0](LICENSE). If you run a modified version as a network service, you
must make your modified source available to its users.
