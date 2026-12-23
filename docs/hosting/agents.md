# Setting up Eigenpost with an AI agent

For an assistant with a root shell on the server: it can install and set up everything here without a browser. Give it
this page. A person with the same shell can run `eigenpost setup` and answer its questions instead.

## Ask the person first

| Answer | Option |
|---|---|
| A full mail server for their domain, or only the webmail for mail kept elsewhere | `--services mail` or `webmail` |
| Mail server: the mail domain | `--domain example.com` |
| Only the webmail: its host name | `--webmail-host webmail.example.com` |
| The first administrator: a new address at the domain, or with only the webmail one that exists | `--admin alice@example.com` |
| Who can sign in: people on their domains, or anyone with a mail account | `--sign-in domains` or `anyone` |
| Do you have an API token for the DNS provider? | `--dns cloudflare`, with the token in a file |

The other names follow from these: `mail.example.com` and `admin.example.com`. `eigenpost setup --help` lists every
option.

## Run it

As root, on Linux with Docker or rootful Podman:

```sh
curl -fsSL https://github.com/eigenpost/eigenpost/releases/latest/download/install.sh | sh -s -- \
  --yes --json --services mail --domain example.com --admin alice@example.com --sign-in domains
```

It never asks. It answers one JSON object on standard output and its progress on standard error, and takes a few
minutes when it installs. Run the same command again after each stop; it goes on where it was, and changes nothing once
all is done.

| Exit status | `state` | Do |
|---|---|---|
| 0 | `done` | Set the `records` that are left, then see [Check](#check). |
| 3 | `waiting` | `message` says for what. `records` are DNS records to set before going on; `link` is for the person. |
| 2 | `invalid` | `problems` names each option that is missing or can't be used. |
| 1 | `failed` | `message` says why, and where the log is. |

A record's `type`, `name` and `value` are what to set, and `found` is what is there now. `state` is `missing`,
`wrong` or `published`.

## Secrets

Never an option, never in the conversation:

- **The administrator's password** is theirs. Leave it out, and setup stops with a `link`: give it to the person, who
  chooses the password there. That finishes setup.
- **The DNS token** goes in a file the person writes, named by `EIGENPOST_DNS_TOKEN_FILE`. With it setup sets every
  record itself. It leaves a name that leads elsewhere as it is, unless given `--replace-records`: ask first.

## Check

```sh
eigenpost status --json
```

`checks` has each thing outside Eigenpost that mail needs, with `ok` and, when it isn't, `fixAt`:

- `DNS provider`: `records` lists what to set; `zoneFiles` are files with all of them, for a provider that imports those.
- `hosting provider`: outgoing port 25 (`port25`) and reverse DNS (`reverseDNS`). Usually only the person can ask for
  these, in the provider's own panel. Tell them the server's address and the mail host's name.
- `this server`: `https` names the address that doesn't answer, and why.

## Later

`eigenpost upgrade`, `eigenpost rollback --yes`, and `eigenpost setup --yes --json --admin-host NAME` to add an address
for the admin app.
