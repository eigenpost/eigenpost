# Setup and settings

JSON; errors as in `docs/api/errors.md`. Times RFC 3339 UTC.

## Setup (no session)

Served by the setup service, at the admin app's address, until setup is done; from then on the admin app is
there, which has none of these paths (`404 not_found`).

| Method and path | Body / answer |
|---|---|
| `GET /api/v1/setup` | `{needed, step, bundled, passwordMinLength, domain}`. `passwordMinLength` is the shortest password the first administrator's server takes, `null` when unknown; `domain` is the administrator's at step `signin` with an existing server, else `null` |
| `POST /api/v1/setup/code` | `{code}` → 204 and a host-only `eigenpost_setup` cookie (1 hour); `403 setup_code_invalid` |
| `POST /api/v1/setup/server` | `{kind: "bundled"}` \| `{kind: "existing", domain}` \| `{kind: "existing", imap: {host, port, tls}, smtp: {host, port, tls}}` → `{imap, smtp, sieve}` (`sieve` null when none; for `bundled`, the `bundled` block's `sieve`); `422 mail_server_unreachable` with `which: "imap"\|"smtp"`; `404 not_found` for a domain nothing is found for |
| `POST /api/v1/setup/administrator` | `{address, password}` → 204. Bundled: creates the mailbox, and its domain while the server has none (`400 invalid_request`, `field: "address"` for a domain it doesn't have); existing: signs in at the server, to prove the password. The person becomes the first administrator; nobody is signed in. `422 password_rejected`, `401 invalid_credentials` |
| `POST /api/v1/setup/sign-in` | `{signIn: "domains" \| "anyone"}` → `{admin, webmail}`, the two apps' addresses (`webmail` null when unknown), and setup is done. `domains`: the server's own domains may sign in, or with an existing server the administrator's; `anyone`: every address. `422 signin_locks_you_out` when the operator file's rules would then stop the administrator |

`step` is one of `code`, `server`, `administrator`, `signin` (who can sign in), `done`; it's stored, so an
interrupted setup resumes. `tls` is `tls`, `starttls` or `none`. Every route but `GET` and `code` needs the
setup cookie: `403 setup_code_invalid` without it.

The code: 6 groups of 4 letters and digits, in the log and in `<data dir>/setup-code` (mode 0600) while setup isn't
finished. A start keeps the code that file has. Wrong codes count against the sign-in rate limit.

### Before anything is installed

The installer's first pages, served at the server's own address over a certificate for it, or on
`127.0.0.1:8093` for an SSH tunnel. The code and cookie are the same; the code opens the rest of setup too.

| Method and path | Body / answer |
|---|---|
| `GET /api/v1/setup` | As above with `step` `choose`, `addresses` or `install`, and `before: {answers, private, portsTaken}`: what was answered (`null` at first), whether the server's own address is private, and whether another web server has port 80 or 443 |
| `POST /api/v1/setup/answers` | `{kind: "mail", domain, mailHost, adminHost, publicIP?}` \| `{kind: "webmail", webmailHost, adminHost, publicIP?}` → 204; `400 invalid_request` with `field` |
| `GET /api/v1/setup/addresses` | `{records: [{name, type, value, state, found}], ready}`, looked up now at the domain's own name servers. `state` is `published`, `missing` or `wrong`; a missing `AAAA` doesn't hold up `ready` |
| `POST /api/v1/setup/addresses` | `{provider, fields, token, replace}`, as in the DNS setting, → the same answer once the records are set. Another address there stays unless `replace`. `422 dns_token_failed` with `problem`: `token`, `unreachable`, `no_zone`, `write`. The install keeps the provider |
| `POST /api/v1/setup/install` | `{}` → as below; `409 not_ready`, `busy` or `installed` |
| `GET /api/v1/setup/install` | `{operation: {state, step, error} \| null, next, forwards: [{host, to}]}`. `next` is where setup goes on; this service ends when the new ones start |

## Settings (administrators)

`GET /api/v1/admin/settings` → every key below as `{value, source: "dashboard"|"file"|"default", fileSet}`; `fileSet` is
true when the operator file sets the key, whatever `source` is, so the app can say what `DELETE` goes back to.
`PUT /api/v1/admin/settings/{key}` with the value → `{value, source, fileSet}`; `DELETE` → back to the file's or the
default. `400 invalid_request` with `field`. Changes apply within a second, no restart.

| Key | Value |
|---|---|
| `assistants` | `{enabled}`: on or off for everyone who can sign in |
| `mailServers` | `{default: server \| null, domains: [{domain, server}]}`, server `{imap: {host, port, tls}, smtp: {host, port, tls}, sieve: {host, port, tls} \| null}` |
| `access` | `{rules: [{match, signIn, addAccount}]}`, as in [access.md](access.md); it alone decides who may sign in and be added, and its `domains` hold each domain's own web address |
| `webmail` | `{url}` (absolute `https`, `http` only for `localhost`) |
| `systemMail` | `{address, name, mailbox, smtp: {host, port, tls}, username, passwordSet, invitations: {address, mailbox, username, passwordSet}}`; `PUT` takes `password` and `invitations.password` (each omitted keeps the stored one), never answers them. With `mailbox` set (a system mailbox on the bundled server) `PUT` takes only `mailbox`, `name` and `invitations.mailbox`; see [System emails](#answers-in-detail). Otherwise as before: `invitations` is the sender of invitation mail, on the same `smtp`; `invitations.address: ""` turns it off, and invitations then come from `address` |
| `POST settings/systemMail/test` | the same body as `PUT` plus `which: "system" \| "invitations"` (default `"system"`; all optional: what is left out comes from the setting in force) → `204` once a test message from that sender to the signed-in administrator's address was accepted; `422 system_mail_failed` with `stage: "connect"\|"tls"\|"auth"\|"send"` and a plain `message`; `400 invalid_request` with `field` for a body that fails validation; `429 too_many_attempts` with `Retry-After` past 5 tests a minute per administrator (each sends real mail). Nothing is saved |
| `GET settings/systemMail/mailboxes` | `{mailboxes: [address]}`: every address of the bundled server's system mailboxes, sorted. `404 not_supported` without a bundled server running the Eigenpost build of mox |
| `dns` | `{provider, fields, tokenSet, zones: [zone], warnings: [warning]}`; `provider` is one of `"cloudflare"`, `"hetzner"`, `"route53"`, `"digitalocean"`, `"desec"`, `"rfc2136"`, or `""` (none); `fields` are the provider's plain settings, answered: `route53` has `accessKeyId` and `region` (default `us-east-1`), `rfc2136` has `server` (`host:port`), `keyName` and `keyAlgorithm` (default `hmac-sha256`; also `hmac-sha512`, `hmac-sha384`, `hmac-sha224`, `hmac-sha1`), the others none (`{}`). The `token` is the provider's one secret: its API token, Route 53's secret access key, or the TSIG key (base64); sealed and never answered. `zones` are the zones the provider answers for that hold one of the server's domains, sorted. `PUT` takes `{provider, fields, token}` (`token` omitted keeps the stored one, only while `provider` stays the same) and checks the provider first: `400 invalid_request` with `field: "fields.<name>"` for a missing, unknown or malformed field, or `field: "token"` for none at all; `422 dns_token_failed` with `problem`: `token` (refused), `unreachable` or `no_zone` (it reaches none of the server's domains); saved with `warnings`: `more_zones` (it reaches zones the server has no domain in; only for providers that list their zones) and `more_than_dns` (it can change more than DNS; Cloudflare only). `DELETE settings/dns` disconnects; records already published stay. Bundled only |
| `versionCheck` | `{enabled}`: whether the server asks GitHub daily for a newer Eigenpost release, for the Overview's `new_version` item and one mail to the administrators per version. `{enabled: true}` with `source: "default"` until saved; the operator file never sets it. Off, no request leaves the server |
| `humanCheck` | `{siteKey, secretSet}`: the Cloudflare Turnstile widget's site key, `""` while the check is off, and whether its secret is set; the secret is sealed and never answered. Without a stored value it is the operator file's `turnstile.siteKey` with `EIGENPOST_TURNSTILE_SECRET`; a stored value wins over both, and is in force at the next sign-in. `PUT` takes `{siteKey, secret}`: `secret` omitted keeps the one in force; `siteKey: ""` turns the check off (even over the file's) and drops the stored secret. A site key is checked with Cloudflare first, by a `siteverify` call with its secret: `422 human_check_secret_failed` with `field: "secret"` and `problem`: `secret` (Cloudflare refused it) or `unreachable`; nothing is saved. `400 invalid_request` with `field: "siteKey"` for a malformed key or a secret sent without one, `field: "secret"` for a site key with no secret anywhere. See [Test vectors: human check](#test-vectors-human-check) |
| `adminHosts` | `{hosts: [name]}` (host names or IP addresses, the latter for reaching the admin app by address); on the bundled server each is added to mox's web server, which gets its certificate; a host mox already serves as another site (a handler that isn't Eigenpost's, or a domain redirect) is refused with `409 host_in_use` and `field: "hosts[i]"`; with no webmail site on mox to copy, `409 webmail_site_missing` and `field: "hosts"`; a save mox refuses, `409 web_server_refused`; mox not answering, `503 mail_server_unavailable`. Nothing is kept on any of them |

`POST /api/v1/admin/settings/mailServers/test` with a server → `{ok, which: null\|"imap"\|"smtp"\|"sieve"}`.

### Test vectors: human check

`PUT /api/v1/admin/settings/humanCheck`, starting from no stored value and no file check; Cloudflare knows `good`,
refuses `wrong`. Each row starts from the state the row above left.

| Body | Answer | `value` after |
|---|---|---|
| `{"siteKey":"0x4AAAAAAAexample"}` | `400`, `field: "secret"` | `{"siteKey":"","secretSet":false}` |
| `{"siteKey":"0x4AAAAAAAexample","secret":"wrong"}` | `422 human_check_secret_failed`, `problem: "secret"` | `{"siteKey":"","secretSet":false}` |
| `{"siteKey":"not a key","secret":"good"}` | `400`, `field: "siteKey"` | `{"siteKey":"","secretSet":false}` |
| `{"siteKey":"0x4AAAAAAAexample","secret":"good"}` | `200` | `{"siteKey":"0x4AAAAAAAexample","secretSet":true}` |
| `{"siteKey":"0x4AAAAAAAother","secretSet":true}` | `200` (secret `good` kept) | `{"siteKey":"0x4AAAAAAAother","secretSet":true}` |
| `{"siteKey":"","secret":"good"}` | `400`, `field: "siteKey"` | `{"siteKey":"0x4AAAAAAAother","secretSet":true}` |
| `{"siteKey":""}` | `200` (off) | `{"siteKey":"","secretSet":false}` |

## Keys (administrators)

`GET /api/v1/admin/keys` → `{keys: [{id, createdAt, active, keyset}], resealing, resealFailed}`. `keyset` is `webmail` or
`admin` (the admin's own secrets); each has one active key. `resealFailed` is true when the
last resealing pass stopped before finishing (some secrets are still sealed with an older key); rotating again
clears it and starts a new pass.
`POST /api/v1/admin/keys/rotate` → 202; a new active key in each keyset, stored secrets resealed in the background
(`resealing` true meanwhile). Written to the activity log as `keys.rotate`; settings changes as
`settings.<key>`.

## Bundled-only pages on other servers

`GET /api/v1/admin/app` gains `bundled: bool` and `publicAddresses: {ipv4: string|null, ipv6: string|null}`,
the server's own public addresses for the records an admin host needs (from the bundled server's
configuration, else the operator's setting or what the server's outgoing interface reports). The mail routes keep answering `404 not_found` without a
bundled server.

## Answers in detail

- **Who sees setup:** an install with no users at all on its first start with this version, and without
  `EIGENPOST_BOOTSTRAP_ADMIN_EMAIL`. Every other install starts with `step` `done`. An administrator appearing
  by any other route ends setup.
- **The code** is sent as typed or pasted; case and dashes don't matter. The install's setup link carries it
  as `?code=`, which the page takes and removes from the address, as it does `admin` and `signin`: the
  administrator's address and who can sign in, when `eigenpost setup` was told them.
- **Without the setup cookie**, `GET /api/v1/setup` answers `step: "code"` whatever step is stored.
- **`409 setup_done`**: another setup finished first; the page sends the person to the admin app. A setup
  route after that answers `404 not_found`, read the same way.
- **After the last step** the setup service stops and the admin app starts in its place; the page asks
  `GET /api/v1/setup` until it answers 404, then opens `admin`. The administrator signs in there.
- **The admin app's address:** an operator file that names none gets the one setup was opened at, saved as
  `adminHosts`. Brand, two-factor, the webmail's address and sign-in providers are next steps on the admin
  app's Overview.
- **The existing-server step** saves the server as `mailServers.default` and signs in with the full address;
  a server that wants only the local part is set up in Settings afterwards.
- **`DELETE settings/{key}`** answers `200` with the value now in force and its `source`.
- **Unset values keep their shape:** `webmail` is `{url: ""}`; `systemMail` is `{address: "", smtp: {host:
  "", port: 0, tls: "tls"}, username: "", passwordSet: false, invitations: {address: "", username: "",
  passwordSet: false}}`.
- **The invitation sender** needs `systemMail` set (`400 invalid_request`, `field: "invitations.address"`
  otherwise). `invitations.username: ""` with no password sends without signing in, like `systemMail`. A send
  that fails from it is reported as failed; it is never retried from `systemMail`'s address.
- **`mailServers`** from the admin app are merged with the file's `servers` per domain, the admin app's
  first; a domain in both keeps the file's other fields. The admin app's `default` replaces the file's. A
  host the file reaches with the PROXY header is refused here (`400`).
- **`field`** in a `400` is a path into the value, as `rules[0]` or `domains[1].server.imap.host`.
- **Key ids** are decimal strings; `createdAt` is when Eigenpost first saw the key. Rotating while resealing
  adds the key and queues another pass.
- **Admin hosts on the bundled server** get a forward in mox's web server shaped as the install writes it;
  hosts no longer listed are removed from it. Without the install's forward to copy, `409
  webmail_site_missing` with `field: "hosts"`. No answer carries mox's or Go's own error text.
- **Admin host check:** `POST /api/v1/admin/settings/adminHosts/check` `{hosts: [name]}` → `[{host, ok,
  addresses: [ip]}]`: what each name resolves to in public DNS (A and AAAA), `ok` when one of them is one of
  the server's `publicAddresses`. Resolved by the server, a few seconds at most; up to 20 names.
- **Finding a server in Settings:** `POST /api/v1/admin/settings/mailServers/find` `{domain}` → a server as
  in `mailServers` (`sieve` null when none), found the way setup finds one; `422 mail_server_unreachable`
  with `which` when found but not answering, `404 not_found` when nothing is found.
- **System emails** (`systemMail`): what Eigenpost sends itself, from one address: password resets, set-password
  links, invitations, sign-in codes and security notices.
  - **From a system mailbox on the bundled server** (`mailbox` set): the administrator picks the mailbox and the
    name shown; Eigenpost does the rest. On `PUT` it sets `address` to `name <mailbox>`, `smtp` to the bundled
    server's submission endpoint, `username` to `mailbox`, and makes the mailbox a send key named `Eigenpost`
    (replacing an older one of that name) whose key becomes the stored password, never shown. Moving to another
    mailbox, or to another mail server, removes the `Eigenpost` key from the mailbox left. `invitations.mailbox`:
    `""` sends invitations from `mailbox`, else another system mailbox, keyed the same way. `422
    not_system_mailbox` with `field` (`mailbox` or `invitations.mailbox`) for an address that isn't one; `404
    not_supported` without the bundled server; `503 mail_server_unavailable` when it doesn't answer (nothing saved).
  - `name` is 1–64 characters, no `<`, `>` or `"`; `""` sends with the address alone.
  - **On `GET`**, `mailbox` is the sending mailbox whenever the setting in force sends through the bundled
    server's submission endpoint as one of its system mailboxes, whoever wrote it (the operator file, the
    environment or the admin app); else `""`. `name` is the display name in `address`, `""` without one.
    `invitations.mailbox` likewise.
  - **Another mail server** (`mailbox: ""`): `address`, `smtp`, `username` and `password` as before.
  - **The test** (`POST settings/systemMail/test`) takes the same body. From a system mailbox it signs in with a
    key made for the test and removed after it, so nothing is saved.
  - Activity `settings.systemMail` names the mailbox, never a key.
- **No sign-in for Eigenpost's sender:** `PUT settings/systemMail` with `username: ""` and `password: ""` means the
  server takes mail without signing in; the stored password is removed. Leaving `password` out keeps it.
- **Not locking oneself out:** as for `PUT settings/access` in [access.md](access.md).
- **Brands without a bundled server:** a domain the access rules name as in [access.md](access.md) can be
  branded, besides the bundled server's domains and `servers`/`mailServers.domains` entries.

