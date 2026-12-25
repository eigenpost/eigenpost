# Administration

The dashboard of an Eigenpost install that runs its own mail server (the `bundled` block in
[server-config.md](server-config.md)). Domains, mailboxes, addresses and aliases live in that mail server and
are read and changed through it; Eigenpost stores only brands and sign-in provider settings.

Every route is under `/api/v1/admin/`, JSON, for administrators whose session finished two-factor (`403
administrator_required` otherwise). Without a `bundled` block, the mail routes answer `404 not_found`. Errors as in [errors.md](errors.md).

| Method and path | Body / answer |
|---|---|
| `GET domains` | `[{domain, ready, checkedAt, mailboxes, disabled, catchAll, signInAt, webmail, webmailSource, signInOnlyThere}]`; never checks DNS; `signInAt` is the address its people must sign in at, `""` when anywhere; `webmail` its web address in force (`null` when there is none at all), `webmailSource` where that comes from (`domain`, `file`, `server`), `signInOnlyThere` whether its people are limited to it ([access.md](access.md#each-domains-own-lists)) |
| `POST domains` | `{domain}` → 201 with the domain object and `routedElsewhere`; creates `postmaster@`, `abuse@` and `noreply@` (below) |
| `DELETE domains/{domain}` | 409 `domain_not_empty` while it has mailboxes |
| `GET domains/{domain}/records` | `{records: [string]}`; no check |
| `GET domains/{domain}/checks` | `{ready, checkedAt, checks: [{area, ok, errors[], warnings[], instructions[]}]}`; `POST` checks afresh |
| `GET domains/{domain}/system-addresses` | `[{kind: "postmaster"\|"abuse"\|"noreply", address, state: "ready"\|"missing"\|"in_use", deliverTo[], problem: ""\|"no_key"\|"refused"\|"dns"}]` |
| `PUT domains/{domain}/system-addresses/{kind}` | `{deliverTo[]}` for `postmaster` or `abuse` → 200 with the list; `409 exists` when a mailbox has the address |
| `POST system-addresses` | makes every domain's missing ones → `{failed: [domain]}`; `409 no_mailbox_here` when the administrator's own mailbox is elsewhere |
| `GET mailboxes?domain=` | `[{address, addresses[], disabled}]` |
| `POST mailboxes` | `{address, password}` → 201, `{address, invite: email}` → 201 with the invitation, or `{address, system: true}` → 201, a system mailbox with no password. A new mailbox keeps no copies of refused mail until its owner turns them on |
| `POST mailboxes/{address}/password` | `{password}` → 204 |
| `POST mailboxes/{address}/disabled` | `{disabled: bool}` → 204 |
| `DELETE mailboxes/{address}` | `{confirm: address}` must equal the address (`400 confirm_mismatch`); `409 last_administrator` for one's own last admin mailbox |
| `POST mailboxes/{address}/addresses` | `{address}` → 201; `DELETE mailboxes/{address}/addresses/{extra}` → 204 |
| `GET aliases?domain=` | `[{address, members[], public}]` |
| `POST aliases` | `{address, members[], public}` → 201; `PUT aliases/{address}` same body; `DELETE aliases/{address}` |
| `GET brands` | `[{id, name, accent, accentDark, radius, logoHeight, surfaces, surfacesLight, logoUrl, logoDarkUrl, markUrl, markDarkUrl, iconUrl, faviconUrl, language, hosts[], domains[], users[]}]` |
| `POST brands` | multipart: fields + optional `logo` → 201 with the brand |
| `PUT brands/{id}` | multipart, same fields → 200; `DELETE brands/{id}` → 204 |
| `PUT brands/{id}/assignments` | `{hosts[], domains[], users[]}` → 200 with the brand |
| `GET brands/{id}/mail`, `POST brands/{id}/mail/preview`, `POST brands/{id}/mail/send` | The brand's system mail preview: see [system-mail.md](system-mail.md#brand-editor-preview) |

| `GET providers` | `[{provider, configured, source: "dashboard"\|"file"\|"none", clientId, tenant, secretSetAt, redirectUris[], consoleUrl}]` |
| `POST providers/{provider}/test` | `{clientId, secret, tenant, directoryId?}` → `{ok, problem: "client_id"\|"secret"\|"unreachable"\|null}` |
| `PUT providers/{provider}` | `{clientId, secret?, tenant, directoryId?}` → 200; tests first, `422 provider_test_failed` with `problem` on failure; omitting `secret` keeps the stored one |
| `DELETE providers/{provider}` | back to the file's, or off |

`GET /api/v1/accounts` gains nothing; accounts on the bundled server report
`features: {"filters": false, "autoReply": false, "reason": "server"}`; `reason` is left out when
nothing is off for a server reason.

Answers in detail:

- **Without a bundled server** `GET domains`, `POST domains` and `DELETE domains/{domain}` answer from the
  [`access`](access.md#each-domains-own-lists) setting's domain entries instead of 404: `GET` lists them in stored
  order with `mailboxes: 0`, `ready`/`checkedAt` `null`, `checking` and `disabled` `false`, `catchAll` `null`; `POST
  {domain}` adds an empty entry (`{domain}` alone, so `signInOnlyThere` is what the file says) → `201` with the
  domain object and `routedElsewhere: false`, `400 invalid_request` `field: "domain"` for one that isn't a domain or
  is listed already; `DELETE` removes the entry → `204`, `404 not_found` for one not listed. Activity `domain.add`
  and `domain.remove`, as with a bundled server. Every other domain route still answers 404.
- **A domain's web address** answers once its name points at this server and a web server in front of Eigenpost
  takes the name and has its certificate. On a bundled server, saving the address does both on the mail server's
  web server (see [access.md](access.md#each-domains-own-lists)); its A/AAAA records join the domain's records
  (`GET domains/{domain}/dns`, the zone files, publishing), and `POST settings/adminHosts/check` `{hosts: [host]}`
  checks the name, as for the admin hosts. Without one, the operator's own proxy must serve the name.
- `POST domains` → `201` with the domain object plus `routedElsewhere` (boolean): `true` when a `servers`
  entry, the operator file's or the admin app's mail server settings, still sends the domain's mail to a server
  other than the bundled one, which it does before the bundled server's domains
  ([server-config.md](server-config.md#the-bundled-mail-server)). Sign-in then still goes there until the entry
  is removed: in the admin app, or in the file with `eigenpost config server-remove <domain>` and a restart.
  `POST mailboxes` with a password → `201` with the mailbox
  object, with `invite` → `201` with the invitation (as `POST /api/v1/admin/invitations` answers);
  `POST mailboxes/{address}/addresses` → `201` with the mailbox; `POST aliases` and `PUT aliases/{address}` →
  `200`/`201` with the alias. Every `DELETE` → `204`.
- A domain's system addresses are `postmaster` and `abuse`, which deliver to the mailboxes in `deliverTo` (at
  first the administrator's who added the domain), and `noreply`, a system mailbox that mail Eigenpost sends
  about the domain's mailboxes comes from: invitations, password links, codes and security notices. `missing`
  is one not there yet; `in_use` is one an ordinary mailbox has, left as it is. `problem` is why `noreply`
  couldn't send last, since the server started: that mail went out from the System emails sender instead, as
  it does for a domain without one; `dns` is a domain whose last check
  found SPF, DKIM or DMARC wrong, or that was never checked. None of them is in `GET mailboxes`, `GET aliases` or the counts, and
  removing the domain removes them. DMARC and TLS reports keep their own addresses.
- `GET mailboxes?domain=` lists mailboxes whose own address is in that domain; `addresses` are only the extra
  ones.
- Brands are named designs given to web addresses (`hosts`), mail domains (`domains`) and people (`users`,
  their sign-in addresses). Which one is shown is in [pages-and-branding.md](pages-and-branding.md#branding).
  `POST brands` and `PUT brands/{id}` take multipart fields `name` (required, 1–64 characters, unique, else
  `409 brand_name_taken`), `accent`, `accentDark`, `radius`, `language` (optional) and files `logo`, `logoDark`, `mark`, `markDark`, `icon` and `favicon`
  (each optional; `removeLogo`, `removeLogoDark`, `removeMark`, `removeMarkDark`, `removeIcon`, `removeFavicon` set to
  `true` drop one). `favicon`
  is an SVG or a square PNG of at least 32×32, at most 100 KB (`400 invalid_request`, `field: "favicon"`,
  otherwise): a simpler mark for the browser tab. `logoHeight` (integer 16–64) and
  `surfaces`, `surfacesLight` (JSON objects with the brand object's surface keys, each a `#rrggbb` colour) are optional
  fields too; a surfaces object whose `foreground` doesn't read at 4.5:1 on its `background` (or on the mode's default
  background) answers `400 invalid_request` with `field` naming it, e.g. `surfacesLight.foreground`. `accentDark` is the accent
  for dark mode; without it dark mode uses `accent` where it reads, as before. `logoDark` is the logo shown in dark
  mode; without it the `logo` shows in both. `mark` and `markDark` are the small square mark the sidebar shows,
  light and dark, taken like `logo` (PNG or SVG, at most 256 KB; `400 invalid_request`, `field: "mark"` or
  `"markDark"`, otherwise); without them the page falls back as the [mark vectors](pages-and-branding.md#test-vectors-mark)
  say. `icon` follows the operator file's rules for `icon` (square PNG,
  at least 512×512, at most 512 KB; `400 invalid_request`, `field: "icon"`, otherwise) and is the app icon,
  favicon, and the mark where the brand has no `mark`.
  `radius` is a CSS length string; `logoUrl`, `logoDarkUrl`, `markUrl`, `markDarkUrl`, `iconUrl` and `faviconUrl` are strings or `null` (`markUrl` and
  `markDarkUrl` only the brand's own mark files, without the page's fallbacks); `accent` and `radius` are `null` when
  unset. The `id` is opaque.
- `PUT brands/{id}/assignments` replaces the brand's lists. A host, domain or user is given to one brand at a
  time: giving it here takes it from another brand. Hosts and domains are lower-cased names; users are
  addresses of existing Eigenpost users (`400 invalid_request`, `field: "users"`, otherwise).
- Brands live only here. At start, each `servers[].brand` in the operator file is copied in once, when no brand
  of the same name exists yet (ignoring case): its look, logo, icon and `language`, given to the entry's webmail hosts
  and to its domains that aren't patterns. The file's brand is not read after that; start logs a line naming each
  entry whose `brand` can be removed from the file.
- `language` (optional) is a language code the brand suggests ([preferences.md](preferences.md#languages)); `null`
  when unset.
- Brands that existed per domain before become one brand each, named after the domain and given to it.
- Providers: `tenant` is `null` for Google; `clientId` and `secretSetAt` are `null` when it isn't set up. `POST providers/{provider}/test` without `secret` tests the stored
  one (`problem: "secret"` when none is stored). The test asks the provider's token endpoint for a token without any user:
  `problem` is `"client_id"` when the provider refuses the client (unknown app, directory or any other refusal of the
  registration), `"secret"` when it knows the client but refuses the secret, and `"unreachable"` only when no OAuth
  answer came back (network or TLS failure, timeout, 5xx, 429, or an answer that isn't an OAuth error). Microsoft can
  only test an app inside one directory: with `tenant` `common`, `organizations` or `consumers`, the test and `PUT`
  take `directoryId` (the app's Directory (tenant) ID, from its Overview page), used for the test only and not
  stored; without it they answer `400 invalid_request`, `field: "directoryId"`.
- `GET domains`: `ready` is true when mox's required checks (`reverse_dns`, `mx`, `tls`, `spf`, `dkim`,
  `dmarc`) have no errors; a DMARC record whose reports go to another address than mox's isn't one. `ready`
  and `checkedAt` are the last result, `null` when never checked; the answer never waits on DNS. A domain whose result is missing or over 5 minutes old is checked in the background (at
  most 4 at once, one per domain). `mailboxes` counts every mailbox with any address in the domain (what
  blocks removing it), so it can exceed the domain's own list. `catchAll` is the mailbox taking mail for
  unknown addresses, or `null`.
- Check results are stored, so a restart or deploy keeps the last ones. Each domain object also carries
  `checking` (boolean): a check for it is running now.
- `GET domains/{domain}/checks` answers the stored result at once, with `checkedAt`, and starts a check in the
  background when it is missing or over 5 minutes old; `checking` says so. With no stored result it answers
  `{ready: null, checkedAt: null, checking: true, checks: []}`. Requests for the same domain share one check.
  `POST` always checks afresh and waits. `records` are record lines
  only, each one string (DKIM joined). `checks[].area` is one of `dnssec`, `reverse_dns`, `mx`, `tls`,
  `dane`, `spf`, `dkim`, `dmarc`, `host_tls_rpt`, `domain_tls_rpt`, `mta_sts`, `srv`, `autoconfig`,
  `autodiscover`.
- The `postmaster@` mailbox a domain is created with belongs to the domain: not listed, not counted, removed
  with it.
- A body or path that fails validation answers `400 invalid_request` with `field` where one field is at
  fault. A refusal from the mail server answers the same code with a fixed message (`The mail server refused
  the change.`) and the field when known; the server's own words go to Eigenpost's log, never to the client. A
  password it refuses is the exception, `422 password_rejected` with its reason; an address already there,
  `409 exists` (invitations too).
- A domain is two or more dot-separated labels of 1–63 letters (any script), digits or inner hyphens, 253
  characters at most. An address is a local part of 1–64 characters (a space only inside quotes) at such a
  domain.
- An install without a bundled mail server answers `404 not_found` on the domain, mailbox and alias routes;
  the dashboard shows "No mail server to manage" there.

Times are RFC 3339 UTC strings. Every change is written to the activity log (below) and the server log.

## Domains

| Method and path | Body / answer |
|---|---|
| `GET domains/{domain}/second-factor` | `{required: bool}` |
| `PUT domains/{domain}/second-factor` | `{required: bool}` → 204. Required: mailboxes sign in with a second factor, and mail apps with app passwords only. New domains start required. Activity `domain.second_factor` |
| `PUT domains/{domain}/catch-all` | `{mailbox: address \| null}` → 204. The mailbox must exist (`400 invalid_request`, `field: "mailbox"`). |
| `POST domains/{domain}/disabled` | `{disabled: bool, confirm?: domain}` → 204. Turning off needs `confirm` equal to the domain (`400 confirm_mismatch`). A domain that's off refuses mail in and out. |
| `GET domains/{domain}/client-settings` | `{imap: {host, port, security}, smtp: {host, port, security}}`, `security` one of `tls`, `starttls` |

## Mailboxes

| Method and path | Body / answer |
|---|---|
| `GET mailboxes?domain=&q=` | as 047; `q` filters by any address containing it, case-insensitive |
| `GET mailboxes/{address}` | `{address, addresses[], disabled, system, setPasswordLinks, name, storageUsed, storageLimit, sendLimit, newRecipientLimit}` |
| `PATCH mailboxes/{address}` | `{storageLimit?, sendLimit?, newRecipientLimit?}` → the mailbox |
| `GET mailboxes/{address}/sign-ins` | `[sign-in]`, newest first, at most 50 |
| `POST mailboxes/{address}/set-password-link` | `{sendTo}` → 202 |
| `PUT mailboxes/{address}/system` | `{system: bool}` → 204 |
| `GET mailboxes/{address}/send-keys` | `[{id, name, createdAt, lastUsedAt}]`, oldest first; `id` a string |
| `POST mailboxes/{address}/send-keys` | `{name}` → 201 `{id, name, createdAt, lastUsedAt: null, key}` |
| `DELETE mailboxes/{address}/send-keys/{id}` | → 204 |
| `GET mailboxes/{address}/app-passwords` | `[{id, name, scope, createdAt, lastUsedAt, lastAddress}]`, oldest first |
| `DELETE mailboxes/{address}/app-passwords/{id}` | → 204; activity `mailbox.appPassword.remove` |
| `GET mailboxes/{address}/factors` | `[{id, type, name, createdAt, lastUsedAt}]` (names only) |
| `POST mailboxes/{address}/factors/reset` | `{confirm: address}` → 204: removes every factor and recovery code, signs the mailbox out everywhere and removes its app passwords; `400 confirm_mismatch`; activity `mailbox.factors.reset` |

- Sizes in bytes. `storageLimit` `0` is none; `sendLimit` is messages per day, `newRecipientLimit` first-time
  recipients per day, `0` none. `name` is `""` when unset (read-only here).
- `system` (also in each `GET mailboxes` item): a mailbox used by a system, such as Eigenpost's own system mail. It
  refuses every sign-in, its password included, on every protocol and on the web; it only sends, through submission,
  with a send key as the password (PLAIN, LOGIN or SCRAM). Turning it off makes the password work again. `disabled` still
  wins: a disabled system mailbox refuses its send keys too.
- Set-password link: emails `sendTo`, an address outside the mailbox, a link to choose the mailbox's password
  ([accounts.md](accounts.md#set-password-links)). The administrator never sees or types the password. Valid 72
  hours, used once; sending another cancels the open one. `409 system_mailbox` for a system mailbox (it has no
  password to set); `422 invalid_address` when `sendTo` is malformed or one of the mailbox's own addresses;
  `404 unsupported` when Eigenpost can't send mail (no `systemMail`); `404 not_found` for an unknown mailbox.
  `setPasswordLinks` in `GET mailboxes/{address}` says whether the link can be sent: `false` without `systemMail` or
  for a system mailbox.
- Send keys: `key` is `epsk_` followed by 43 characters, in the `POST` answer only, never again and never logged.
  `name` is 1–64 characters, unique per mailbox (`409 exists`); it shows as the client in the mailbox's sign-ins.
  `lastUsedAt` is `null` until first used and updated at most once a minute. A key works only while the mailbox is
  a system mailbox; keys are kept when it is turned off. `404 not_found` for an unknown key.
- `system` and send keys need the Eigenpost build of mox; another mail server answers `409 not_supported` on the
  four routes (`PUT …/system` and the three send-key routes) and to `POST mailboxes` with `system: true`, and
  leaves `system` `false`. The two app-password routes likewise answer `409 not_supported` on another server; an
  administrator lists and removes a mailbox's app passwords but never creates one (only the person does,
  [accounts.md](accounts.md#app-passwords)). A mailbox made with `POST mailboxes` answers with its `system`. `system: true` with a
  `password` or `invite` is `400 invalid_request` (field `system`). Its activity is `mailbox.add` and
  `mailbox.system.on`.

## Sign-ins

`GET sign-ins?result=failed|all` → `[sign-in]`, failed first then newest, at most 200.

A sign-in: `{address, result, at, firstAt, count, remoteIp, protocol, mechanism, userAgent}`. `result` is
`ok` or the mail server's failure (`badcreds`, `badprotocol`, `ratelimited`, `aborted`, `error`, …); the
attempt is grouped as the mail server groups it, so `count` attempts between `firstAt` and `at`.

## Outgoing mail

| Method and path | Body / answer |
|---|---|
| `GET queue` | `[{id, from, to, subject, size, queuedAt, attempts, maxAttempts, nextAttemptAt, lastAttemptAt, lastError, held}]` |
| `POST queue/{id}/retry` | → 204, tries now |
| `POST queue/{id}/held` | `{held: bool}` → 204 |
| `DELETE queue/{id}` | → 204, removed without a bounce |
| `GET queue/history?days=7&mailbox=&result=all\|failed\|delivered` | `[{id, from, to, subject, finishedAt, delivered, attempts, lastError}]`, failed first, then newest; `days` 1–30; `mailbox` an address on this server |
| `GET queue/hold-rules` | `[{id, mailbox, senderDomain, recipientDomain}]`; an empty string matches anything |
| `POST queue/hold-rules` | `{mailbox, senderDomain, recipientDomain}` → 201 with the rule; `400 invalid_request` without `field` when all three are empty; with `field` (`mailbox`, `senderDomain`, `recipientDomain`) for a mailbox not on this server or a domain that isn't one. New mail that matches waits in the queue, held |
| `DELETE queue/hold-rules/{id}` | → 204; the messages it held stay held until released |

`id` is the mail server's number, as a string. `lastError` is `null` or one line. A message gone meanwhile:
`404 not_found`.

History holds what the mail server kept. Eigenpost has it keep finished messages for 30 days on every mailbox, set
at start and when a mailbox is created, so history begins then.

## Deliverability

| Method and path | Answer |
|---|---|
| `GET deliverability/blocklists` | `[{ip, list, listed, detail}]`; `[]` when the server checks none |
| `GET deliverability/reports?domain=&days=30` | `{dmarc: [{reporter, messages, passed, failed}], tls: [{reporter, succeeded, failed}]}` |
| `GET deliverability/reports/{kind}?domain=&days=30` | `kind` `dmarc` or `tls`: `[{id, domain, reporter, start, end, passed, failed, dkimFailed}]`, newest first; `days` 1–90. `dkimFailed`: DMARC messages whose DKIM didn't pass, even when SPF passed DMARC; 0 for TLS |
| `GET deliverability/reports/{kind}/{domain}/{id}` | one report, below |
| `GET domains/{domain}/report-addresses` | `{dmarc: {address, mailbox}, tls: {address, mailbox}}`; `address` receives the domain's reports, `mailbox` holds them; both `""` when the domain gets none |
| `PUT domains/{domain}/report-addresses` | the same body → 204; `address` is on the domain, `mailbox` a mailbox address on this server (`400 invalid_request` with `field`: `dmarc.address` or `tls.address` for an address that isn't one or isn't on the domain, `dmarc.mailbox` or `tls.mailbox` for an unknown mailbox); both `""` turns that kind off |

A DMARC report: `{reporter, start, end, policy: {domain, p, sp, pct}, rows: [{sourceIp, count, disposition, dkim:
[{domain, selector, result}], spf: [{domain, result}]}]}`. A TLS report: `{reporter, start, end, policies:
[{policy, successes, failures: [{type, sendingMta, receivingHost, count, reason}]}]}`. `id` is a string. A TLS `policy` is the policy's type (`sts`, `tlsa`, `no-policy-found`). Result words are the
report's own (`pass`, `fail`, `none`, …).

## Signing keys

| Method and path | Body / answer |
|---|---|
| `GET domains/{domain}/dkim` | `{keys: [{selector, signing, record, published, removeAt}]}` |
| `POST domains/{domain}/dkim/rotate` | → 200 with the keys |
| `DELETE domains/{domain}/dkim/{selector}` | → 204 |

- `published` comes from the domain's latest checks, never a fresh lookup; `null` before the first check.
- Rotate signs with the spare key and adds a new spare, whose `record` is to publish. The key that stopped signing
  gets `removeAt`, 7 days on, and is removed then. When the spare isn't published yet, rotate answers `409
  spare_not_published` with its `record` and changes nothing; a domain with one key gets a spare first and answers
  the same.
- Removing the signing key is `409 signing_key`.

## DNS and certificates

Bundled only (without `bundled` every route is `404`), and, but for `dns/check`, `dns/summary`, `dns/zones` and the zone
file, only with a DNS provider connected (the `dns` setting in [setup-and-settings.md](setup-and-settings.md)); without one these routes answer
`409 no_dns_provider` and domain health, signing keys and the records to copy are exactly as before.

| Method and path | Body / answer |
|---|---|
| `GET domains/{domain}/dns` | `{zone, records: [{name, type, value, state, found: [value]}]}`: every record the domain needs, `state` one of `published`, `wrong`, `missing`, `manual`; `found` holds the values of Eigenpost's kind seen at that name (for `wrong`) |
| `POST domains/{domain}/dns` | `{name?, type?}`: both given fix that one record, none fixes every `wrong` and `missing` one → 200 with the records. `400 invalid_request`, `field: "name"`, for a record the domain doesn't need |
| `GET certificates` | `[{names: [name], notAfter, lastError}]`: certificates ordered by DNS proof and served by mox; `notAfter` RFC 3339 or `null` before the first order is served; `lastError` a plain line or `null` |
| `POST certificates` | `{names: [name]}` (wildcards one label deep, `*.example.com`) → 202; ordered in the background, and it shows in `GET` once mox serves it, or with `lastError`. `400 name_not_in_zone` with `field: "names"` for a name in no zone the token reaches |
| `DELETE certificates/{name}` | → 204, also when it wasn't there; mox goes back to its own certificate for those names |
| `POST dns/check` | `{provider, fields, token}` as `PUT settings/dns` takes it (`token` omitted uses the stored one, only for the stored provider); saves nothing. → 200 `{zones: [{zone, domains: [domain]}], missing: [domain], canWrite, warnings: [warning]}`: the zones the provider reaches that hold the server's domains, the domains it reaches no zone for, and whether it could add and then delete a TXT record at `_eigenpost-check.<zone>` in the first of those zones (`canWrite: false` with `writeProblem`, a plain line). The same `400` and `422 dns_token_failed` as `PUT settings/dns`; `warnings` as there |
| `GET dns/summary` | With or without a provider. → `{provider, zones: [{zone, records, inPlace}], certificates: {count, nextExpiry}}`: `zones` as `GET dns/zones`, with `inPlace` how many of the zone's records a plain DNS lookup finds at their value (as the Checks page looks); `certificates` those of `GET certificates`, `nextExpiry` the earliest `notAfter` or `null`; `count` 0 and `nextExpiry` `null` without a provider |
| `GET dns/zones` | With or without a provider. → `[{zone, records}]`: every zone that holds a record Eigenpost needs, the server's domains, mail host, admin hosts and sites across them, with how many records fall in it; sorted by zone. Found as below |
| `GET dns/zones/{zone}/file` | With or without a provider. → 200 `text/dns`, `Content-Disposition: attachment; filename="<zone>.zone"`: a BIND zone file (RFC 1035) of every record Eigenpost needs whose name falls in `zone`, across domains, the mail host, admin hosts and sites. `404 not_found` for a zone that holds none of them |

- **What Eigenpost owns.** At each name it needs, only records of its own kind: the MX at the domain; the TXT that
  starts `v=spf1`, `v=DMARC1`, `v=STSv1` or `v=TLSRPTv1`; the DKIM TXT at its selectors; the SRV records it lists;
  A and AAAA at its own hosts; every TLSA (DANE) at `_25._tcp.`, or any `_port._tcp.`, of its hosts; and every
  record at a name it puts a CNAME on (`autoconfig.`, `mta-sts.`). CAA is only ever added. Nothing else in the zone is read as Eigenpost's, changed or deleted.
- **States.** `published`: a record of its kind with the needed value is there. `wrong`: one of its kind is
  there with another value (listed in `found`). `missing`: none of its kind. `manual`: the name is in no zone the
  token reaches; copy it by hand as before.
- **When it publishes.** Missing records go out by themselves when a domain is added, the admin hosts or the
  `dns` setting are saved, and a new spare signing key is made; a removed signing key's TXT is deleted with it.
  A failure there never fails that request; it shows here. `wrong` records change only through `POST`, which
  deletes exactly the wrong values and adds the needed one. Removing a domain removes no records.
- **Certificates** are ordered with a DNS proof (`_acme-challenge` TXT, deleted after), handed to mox, and
  renewed by the daily pass with a third of their life left; mail between servers keeps mox's own certificates.
- **A name's zone** is found by asking DNS for its SOA, label by label up from the name (at the provider's own
  server for `rfc2136`, else the system resolver), then confirmed with the provider; Cloudflare looks it up by
  name. Without a provider, the zone file uses the SOA lookup, else the domain itself.
- **Zone files** hold `$ORIGIN <zone>.` and `$TTL 3600`, then one line per record: name, `IN`, type and value,
  separated by a tab. Names are relative to the zone, `@` for the zone itself; the zone's own records come
  first, then the rest sorted by name in byte order, then by type, then by value. A TXT over 255 bytes is split
  into quoted strings of at most 255, separated by a space.
  No SOA or NS: they are imported into an existing zone, or `$INCLUDE`d in one's own. The first lines are
  comments naming Eigenpost and when it was made; nothing else in the file is a comment.
- Activity: `dns.publish`, `dns.fix`, `dns.certificate`.

### Ownership vectors

Zone records at a name, the record needed there, and the state; the backend keeps them as table tests.

| At the name | Needed | State |
|---|---|---|
| `TXT "v=spf1 mx -all"`, `TXT "google-site-verification=x"` | `TXT "v=spf1 mx -all"` | `published`; the other TXT is never touched |
| `TXT "google-site-verification=x"` | `TXT "v=spf1 mx -all"` | `missing`; Fix adds, deletes nothing |
| `MX 10 old.example.net.` | `MX 10 mail.example.com.` | `wrong`, `found: ["10 old.example.net."]` |
| `MX 10 mail.example.com.`, `MX 20 backup.example.net.` | `MX 10 mail.example.com.` | `wrong`, `found: ["20 backup.example.net."]` |
| `A 192.0.2.1` at `autoconfig.example.com` | `CNAME mail.example.com.` | `wrong`, `found: ["A 192.0.2.1"]` |
| `TLSA 3 1 1 0a0b` at `_25._tcp.mail.example.com` | `TLSA 3 1 1 0c0d` | `wrong`, `found: ["3 1 1 0a0b"]` |
| nothing; the name is in no zone the token reaches | any | `manual` |

### Zone file vector

For the zone `example.com`, these needed records, in any order (as `GET domains/example.com/dns` lists them,
names absolute): `example.com MX 10 mail.example.com.`, `example.com TXT v=spf1 mx -all`,
`2026a._domainkey.example.com TXT v=DKIM1;h=sha256;k=ed25519;p=MCowBQ`,
`_dmarc.example.com TXT v=DMARC1;p=reject;rua=mailto:dmarc-reports@example.com`,
`_mta-sts.example.com TXT v=STSv1; id=20261214`,
`_smtp._tls.example.com TXT v=TLSRPTv1; rua=mailto:tls-reports@example.com`,
`autoconfig.example.com CNAME mail.example.com.`, `mail.example.com A 192.0.2.10`,
`mta-sts.example.com CNAME mail.example.com.`, and `www.example.net A 192.0.2.10` (another zone, left out).
After the header comments, the file is exactly (tabs between fields):

```
$ORIGIN example.com.
$TTL 3600
@	IN	MX	10 mail.example.com.
@	IN	TXT	"v=spf1 mx -all"
2026a._domainkey	IN	TXT	"v=DKIM1;h=sha256;k=ed25519;p=MCowBQ"
_dmarc	IN	TXT	"v=DMARC1;p=reject;rua=mailto:dmarc-reports@example.com"
_mta-sts	IN	TXT	"v=STSv1; id=20261214"
_smtp._tls	IN	TXT	"v=TLSRPTv1; rua=mailto:tls-reports@example.com"
autoconfig	IN	CNAME	mail.example.com.
mail	IN	A	192.0.2.10
mta-sts	IN	CNAME	mail.example.com.
```

A TXT of 300 `a` characters becomes `"aaa…"` (255) and `"aaa…"` (45) on one line. The backend keeps both as
golden tests and parses the file back.

## Suppressed addresses

| Method and path | Body / answer |
|---|---|
| `GET mailboxes/{address}/suppressed` | `[{address, reason, at, manual}]`: addresses the mailbox's mail isn't sent to, after a bounce or complaint (`reason`, one line) or added by hand (`manual`) |
| `DELETE mailboxes/{address}/suppressed/{suppressed}` | → 204, also when it wasn't there; mail to it is sent again. `400 invalid_request`, `field: "suppressed"`, when it isn't an address |

## Overview and the app

| Method and path | Answer |
|---|---|
| `GET overview` | `{counts: {domains, mailboxes, aliases, administrators, queued}, attention: [item], version}` |
| `GET app` | `{webmailUrl, version}` — also for administrators without a bundled server; `version` `null` then |

An attention item: `{kind, target, count}`, `kind` one of `domain_not_ready` (target the domain),
`domain_unchecked`, `queue_failing` (count of messages with a last error), `blocklisted` (target the list),
`sign_in_failures` (count of failed sign-ins in the last hour, when at least 20), `new_version` (target
the newer Eigenpost version, `url` its release page; only while the `versionCheck` setting is on; neutral, not a
problem). `target` and `count` are `null` when not applicable; `url` is only on `new_version`. Overview never waits on DNS: domain items come from the last results.

`webmailUrl` is the operator file's top-level `webmail` address, or `null` when unset.

## Eigenpost's version

The Updates page. The root service on the server does the upgrade, and restarts the admin app halfway: requests fail
meanwhile, and `operation` then says how it ended.

| Method and path | Body / answer |
|---|---|
| `GET upgrade` | `{version, service, checked, newest, operation}` |
| `POST upgrade` | `{grant}`, for the action `upgrade` ([accounts.md](accounts.md#verifying-before-a-sensitive-change)) → `202 {version}`, the newest release it upgrades to; it takes no version. `403 verification_required`; `409 busy`, `newest` or `major`; `502 newest_unknown`; `404 unsupported` without the service |

- `service` is `false` where the server has no such service and is upgraded by hand.
- With `?newest` GitHub is asked for the newest release: `newest` is `{version, notes, automatic}`, or `null` for none
  newer. `automatic` is `false` for a new major version, brought only on the server. `checked` says whether it was
  asked and answered. Without the service, `newest` is what the daily check found.
- `operation` is the server's last install, upgrade or rollback, or `null`: `{kind, from, to, state, step, error,
  started, ended}`, `kind` `install`, `upgrade` or `rollback`, `state` `running`, `done` or `failed`. A failed upgrade
  has gone back to the version before unless `error` says otherwise.

## Administrators

| Method and path | Body / answer |
|---|---|
| `GET users` | `[{id, address, administrator, twoFactor, twoFactorOnServer, createdAt}]`, administrators first then by address. `twoFactor` is on when Eigenpost or the bundled mail server keeps a factor; `twoFactorOnServer` when the mail server does, so its mailbox page resets it |
| `PUT users/{id}/administrator` | `{administrator: bool}` → 204; `409 last_administrator` when it would leave none |
| `POST users/{id}/2fa/disable` | as today |
| `POST users/{id}/sign-out` | → 204, ends every session of that person; on oneself, this session too |
| `GET users/{id}/sessions` | `[{id, device, lastAddress, lastActiveAt, createdAt, current}]` as in [accounts.md](accounts.md#signed-in-now); `current` marks the administrator's own |
| `DELETE users/{id}/sessions/{sid}` | → 204, ends that session; `404 not_found` for an unknown or ended one; the administrator's own current session: `400 invalid_request` |

## Activity

`GET activity?user=&before=` → `{entries: [{id, at, user: {id, address}, action, target}], next}`, newest
first, 100 a page. `id` is a string; `next` is the `before` value for the next page (an opaque string), or
`null`. Kept 90 days.

`action` is one of: `domain.add`, `domain.remove`, `domain.disable`, `domain.enable`, `domain.catch_all`, `domain.report_addresses`, `domain.system_address`, `domain.system_addresses`,
`mailbox.add`, `mailbox.invite`, `mailbox.password`, `mailbox.disable`, `mailbox.enable`, `mailbox.remove`,
`mailbox.limits`, `mailbox.setPasswordLink`, `mailbox.system.on`, `mailbox.system.off`, `mailbox.sendKey.add`,
`mailbox.sendKey.remove`, `mailbox.appPassword.remove`, `mailbox.factors.reset`, `domain.second_factor`, `address.add`, `address.remove`, `alias.add`, `alias.update`, `alias.remove`,
`brand.create`, `brand.set`, `brand.assign`, `brand.remove`, `auth.handoff` (target: the host signed in at; written until 0.19), `provider.set`, `provider.remove`, `queue.retry`, `queue.hold`,
`queue.release`, `queue.remove`, `hold_rule.add`, `hold_rule.remove`, `suppressed.remove` (target: the mailbox),
`dkim.rotate`, `dkim.remove`, `user.grant_admin`, `user.revoke_admin`, `user.disable_2fa`,
`user.sign_out`, `user.end_session` (target: the person's address), `invitation.add`, `invitation.resend`, `invitation.remove`, `settings.<key>` (the
settings key, as `settings.signIn`), `settings.systemMail.test` (a test of the sender, sent or not), `keys.rotate`, `setup.finish`, `upgrade.start`, `upgrade.done`, `upgrade.failed` (target: the version; the end is written in the name of who started it), `import.start`, `import.stop` ([moving-in.md](moving-in.md)). `target` is the address,
domain, provider, queue id or person's address. Never a password, secret or message content.

## Design pass amendments (after the Impeccable critique)

- `GET queue`, `GET queue/history`, `GET sign-ins` and `GET activity` take `domain=`: only messages whose
  sender or recipient is at that domain, sign-ins whose address is, entries whose target is the domain or an
  address at it. Absent: all.
- `POST queue/actions` `{action: "retry"|"hold"|"release"|"remove", ids: [id]}` → `{done: [id], gone: [id]}`;
  at most 500 ids; ids no longer queued are listed in `gone`, not an error. The single-message routes stay.
- Overview's `domain_not_ready` item carries `count`: how many of the required areas fail.

Which server serves an address, with its test vectors: [server-config.md](server-config.md#the-bundled-mail-server).
