# Eigenpost webmail

A self-hosted webmail for the mail accounts people already have, on any IMAP server, Gmail and Outlook
included. One install serves several domains, each with its own name, logo and colours. AI assistants can read
your mail and draft replies; you send. Free software under the AGPL.

With [Eigenpost's mox](https://github.com/eigenpost/mox) it becomes a mail system of your own: an admin app
for domains, mailboxes and who may sign in, scheduled mail that goes out with the webmail stopped, and DNS
records and certificates kept up through your DNS provider. [The installer](https://github.com/eigenpost/server)
sets up all of it on one server.

<p>
  <img src="docs/images/desktop-light.png" alt="The inbox with a conversation open, a second message and a reply tiled beside it" width="100%">
</p>

**[eigenpost.github.io](https://eigenpost.github.io)** · [Documentation](https://eigenpost.github.io/docs/) ·
[Install](https://eigenpost.github.io/docs/hosting/install/) · [User's guide](https://eigenpost.github.io/docs/guide/)

## Develop

Three Go services, auth, the webmail and the admin app, speak IMAP, SMTP and ManageSieve to the mail servers; the two
React apps talk to them over one REST API. With Docker, no Go, Node or Postgres needed:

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
