# System mail

Eigenpost's own mail: links to reset or choose a password, invitations, recovery-address confirmation, codes,
security notices and the admin's test message. Every message is one template: subject, lead, an optional code, an
optional button with its link written out, and a foot, as HTML and plain text, in the person's language and the
look of the brand of the address it is about.

- **On the bundled server** (mox with its identity service) the server makes and sends all of it, its own security
  notices included, from the noreply of the address's domain when that is an address there, else from the System
  emails address. The webmail asks for what only it starts and hands over the looks and languages ahead of time
  ([identity service](#identity-service)). The webmail's own password-changed and password-reset notices are not
  sent there: the server's `passwordChanged` notice covers both, so each change mails once. Notices go to the
  account's email factor when it has one (someone inside the mailbox could delete them there), else into its Inbox.
- **Elsewhere** the webmail renders the same messages and sends them through the System emails sender.

Both renderers are pinned by the same [vectors](#test-vectors), never by shared code.

## Kinds

| Kind | Values | Made by |
|---|---|---|
| `reset` | `link` | both |
| `confirmRecovery` | `link`, `mailbox` | both |
| `invitation` | `link`, `mailbox` | both |
| `invitationAccepted` | `mailbox` | both |
| `setPassword` | `link`, `address` | both |
| `test` | — | both |
| `verificationCode` | `code` | both; the server's email codes too |
| `resetNotice` | — | both |
| `passwordChanged` | — | both |
| `recoveryAddressChanged` | `address` (masked) | both |
| `twoFactorOn`, `twoFactorOff`, `recoveryCodesCreated` | — | both |
| `newVersion` | `version`, `link` (the release page) | both; to every administrator once per new version |
| `newSignIn` | `device`, `ip` | the bundled server |
| `factorAdded`, `factorRemoved` | `name`, `device`, `ip` | the bundled server |
| `factorsReset` | — | the bundled server |
| `appPasswordCreated` | `name`, `device`, `ip` | the bundled server |

`device` and `ip`, when given, show as lines under the lead (`Device: …`, `IP address: …`). Strings live under
`mail.*` in the backend catalogs; the server keeps the same phrases without the `mail.` prefix, plus its own kinds'.
The language is a shipped code; anything else reads as English.

## Brand editor preview

For administrators (`403 administrator_required` otherwise). The message is made as the install makes mail: by the
bundled server when it makes it, else by the webmail. Values are samples, never a real link or code: `link`
`https://mail.example.com/#token=sample`, `mailbox` and `address` `alex@example.com` (`a***@example.net` for
`recoveryAddressChanged`), `code` `123456`, `name` `Phone`, and for `newSignIn`, `factorAdded`, `factorRemoved` and
`appPasswordCreated` also `device` `Firefox on Linux` and `ip` `192.0.2.10`; for `newVersion`, `version` `0.18.0` and
`link` `https://github.com/eigenpost/webmail/releases`.

| Method and path | Request | Response |
|---|---|---|
| `GET /api/v1/admin/brands/{id}/mail` | — | `200 {"kinds": ["appPasswordCreated", …]}`: the kinds this install makes, sorted. The bundled server's own kinds are listed only where it makes the mail |
| `POST /api/v1/admin/brands/{id}/mail/preview` | `{"kind": "reset", "language": "de"}`; `language` optional: the brand's language, else English | `200 {"subject", "text", "html"}`: the message as its recipient reads it, in this brand's look. `html` is a whole document, for a sandboxed frame |
| `POST /api/v1/admin/brands/{id}/mail/send` | as preview | `204`: sent to the administrator's own address, through the install's sender. At most 5 a minute per administrator (`429 too_many_attempts` with `Retry-After`) |

Refusals: `404 not_found` for an unknown brand; `400 invalid_request` with `field: "kind"` for a kind not listed, or
`field: "language"` for a language not shipped; `404 unsupported` from send when Eigenpost has no sender;
`503 mail_server_unavailable` when the bundled server didn't answer; `422 system_mail_failed` with `stage` when the
System emails sender refused the message, as for its test.

The preview shows the brand as saved: save first to see a change.

## Identity service

Served by the bundled server below its identity service (`/identity/`), for its configured clients only: HTTP basic
authentication with the client id and secret (`401 invalid_client` otherwise). Bodies are JSON. Refusals are
`{"error", "reason"}`.

| Method and path | Request | Response |
|---|---|---|
| `POST system-mail` | `{"kind", "to", "account", "language", "values", "look", "from", "preview"}`. `account` is the address the message is about: its look (the address's own, else its domain's, else the default) and its person's language. `language` and `look` (fields as [below](#looks)), when set, are used instead. `from`, when set, must be an address on the server: the System emails test of it | `204` once queued; with `preview: true`, `200 {"subject", "text", "html"}` and nothing sent (`to` not needed) |
| `POST system-mail/looks` | `{"from": "noreply@example.com", "default": {look}, "looks": {"example.com": {look}, "alex@example.org": {look}}}`: every look, by domain or by person's address, and the System emails address. Replaces those before | `204`; `400 invalid_request` with `reason` `look` for a look refused as in `system-mail` |
| `POST system-mail/languages` | `{"languages": {"alex@example.org": "de", "sam@example.org": ""}}`: the person's language by mailbox address, `""` for none. Others stay as they are; an address not on the server is skipped | `204` |

`system-mail` refuses with `400 invalid_request` and `reason` `kind` (unknown), `values` (more than 10, or one over
2000 characters), `link` (not an `http` or `https` address) or `look` (a field over 100 characters, or an `icon` that isn't an
`https` address of at most 300 characters), and
`400 invalid_address` with `reason` `to` or `from`.

The server picks the language as: `language`, else the person's, else the brand's (`look.language`), else English.
It keeps looks and languages across restarts (`identity-mail.json` in its data directory, included in backups). The
webmail hands them over at start, the looks again whenever a brand or the System emails sender changes, and a
person's language whenever they change it.

### Looks

`{"name", "icon", "language", "buttonColour", "buttonText", "radius", "cardRadius", "lightPage", "lightCard",
"lightBorder", "darkPage", "darkCard", "darkBorder", "darkText", "darkLead", "darkMuted", "darkCode", "darkButton",
"darkButtonText"}`, every field optional: unset ones take the default look (`name` `Mail`, black and white). The
webmail makes a look from a brand as its own mail does: name, accent pair, radius and surfaces, and `icon`, the
brand's app icon at the host of the account's mail links (`https://<host>/brand/icon/<hash>`), when it has one and
that host is `https`.

With `icon` set, the header cell's content becomes `<img src="ICON" width="24" height="24" alt=""
style="display:inline-block;vertical-align:middle;border:0;border-radius:6px">&#160;&#160;<span
style="vertical-align:middle">NAME</span>`, the cell's own attributes unchanged; without it, the cell holds the name
alone. The plain text doesn't change.

## Test vectors

`backend/internal/auth/testdata/system-mail-vectors.json`, kept with the same content in the server at
`identity/testdata/system-mail-vectors.json`: a list of `{"name", "kind", "language", "values", "look", "want":
{"subject", "text", "html"}}`, one per kind the webmail makes and one per shipped language, with right-to-left,
escaping and a brand's colours. Both renderers must give `want` exactly. Change a message by changing its strings in
both, then regenerating the file with `go test ./internal/auth -run TestSystemMailVectors -update-vectors` and
copying it to the server.
