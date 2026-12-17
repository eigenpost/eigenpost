# Contacts

The signed-in person's address book. It is kept on their mail server when the server offers one (CardDAV), else in
Eigenpost's database. Every route needs the access token and acts on the caller's own address book only.

## Where contacts are kept

`GET /api/v1/contacts/source` → `200 {"kind": "server" | "eigenpost", "available": true}`, or with `"available": false`
a `reason` naming why (`server_unreachable`). `eigenpost` (Eigenpost's own address book) is a stored name.
`accessAccountId` is present when the primary account is a Google account whose person hasn't allowed its contacts
yet: the page offers **Allow access** (`POST /api/v1/accounts/{accessAccountId}/provider-access`, feature `contacts`,
[accounts.md](accounts.md#provider-access)).

### On Eigenpost's own mail server

A person whose primary mailbox is on the bundled mox and signs in with tokens keeps their address book in mox, over
CardDAV at `bundled.contacts` (default: the admin address's origin + `/dav/card/`), signed in with the mailbox's
access token. `kind` is `server`. Phones and desktop apps reach the same address book with an app password of scope
`calendar` or `both`.

- **The move.** Their contacts kept in Eigenpost's database are copied to mox once: by a background job at start, or
  at their first use of the address book. A card mox has already (same id, or another card with its UID) stays as mox
  has it. The move is recorded per person (`data_moves`, kind `contacts`, with how many the database held); the
  database rows stay, unused, for the release before this one to read.
- **Imports.** Cards an import holds for their address go straight to mox at the next use, also after the move.
- **Until the move.** When mox can't be reached before their contacts were moved, the address book is Eigenpost's own
  (`kind: eigenpost`) and the move is tried again at the next use, start or sign-in. Once moved, mox is the only copy:
  an unreachable mox is `502 contacts_unavailable`.
- Every other server (Stalwart, any IMAP host) keeps today's path, untouched.

### At Google

A person whose primary account signs in through Google keeps their address book in Eigenpost's database until they
allow contacts (scope `https://www.googleapis.com/auth/carddav`). Declining changes nothing, and mail keeps working.
Once allowed, it is Google's default contact list over CardDAV,
`https://www.googleapis.com/carddav/v1/principals/{address}/lists/default/`, signed in with the account's access
token; `kind` is `server`. It is listed with `sync-collection` and `addressbook-multiget` (Google has no
`addressbook-query`), and cards are vCard 3.0. Their contacts kept in the database move in once, and imports at every
use, exactly as on mox above, with the same fallback while Google can't be reached before the move.

- **Access taken back.** Each use first asks Google for the address book itself (`PROPFIND`, depth 0). A `401` or
  `403`, or a grant Google no longer renews, is no access, not an outage: the address book is Eigenpost's own again
  (`kind: eigenpost` with `accessAccountId`), the page offers **Allow access** again, and the contacts routes read and
  write the database. Only Google being unreachable (network, `5xx`) is `502 contacts_unavailable`, once moved.

### Test vectors: where the address book is

| Primary account | Moved | mox's CardDAV | `kind` | Read from |
|---|---|---|---|---|
| Mailbox on the bundled mox, tokens | no | reachable | `server` | mox, after copying the database's contacts |
| Mailbox on the bundled mox, tokens | no | unreachable | `eigenpost` | the database |
| Mailbox on the bundled mox, tokens | yes | unreachable | `server` | `502 contacts_unavailable` |
| Google account, contacts not allowed | — | — | `eigenpost`, with `accessAccountId` | the database |
| Google account, contacts allowed | no | reachable | `server` | Google, after copying the database's contacts |
| Google account, contacts allowed, Google answers `401`/`403` | — | — | `eigenpost`, with `accessAccountId` | the database |
| Google account, contacts allowed | yes | `5xx` | `server` | `502 contacts_unavailable` |
| Password account, `servers` entry with `contacts` | — | — | `server` | that server, with the password |
| Password account elsewhere | — | — | `eigenpost` | the database |

Database `Bob <bob@example.com>` (id `b1`), `Carol <carol@example.org>` (id `c1`); mox already holds a card with UID
`c1` and `Erin <erin@example.org>` → after the move mox holds Bob, its own `c1` and Erin; recorded count `2`.

## List and search

`GET /api/v1/contacts?q=` →

```json
{"contacts": [{"id": "…", "name": "Alice Doe", "addresses": ["alice@example.org"], "note": ""}]}
```

Sorted by name. `q` matches any part of the name or an address, ignoring case.

**Errors**: `502 contacts_unavailable` when the server's address book can't be reached.

## Add

`POST /api/v1/contacts` with `{"name", "addresses", "note"}` → `201` with the contact.

- Addresses are normalised and repeats dropped; at least one is required. The name is at most 200 characters, the
  note at most 2,000.
- `400 invalid_request` without an address, with an address that isn't one, or with a name or note too long.
- `409 contact_exists` with `{"id"}` when an address is already saved.
- `409 too_many_contacts` at 10,000 contacts.

## Change

`PUT /api/v1/contacts/{id}` with the same body → `200`. The card's other fields (those Eigenpost doesn't edit) are kept.
`404 not_found` when it is gone; `409 contact_exists` when another contact has one of the addresses.

## Remove

`DELETE /api/v1/contacts/{id}` → `204`, also when it was already gone.

## Import

`POST /api/v1/contacts/import`, body `text/vcard` → `200 {"added": n, "skipped": n}`. Cards without an address, or
whose addresses are all saved, are skipped. Over 5,000 cards or 5 MB is `413 too_large`; a file that isn't vCard is
`400 invalid_request`.

## Export

`GET /api/v1/contacts/export` → every contact as `text/vcard`, with
`Content-Disposition: attachment; filename="contacts.vcf"`.

## Test vectors: suggestions

Compose suggests addresses from contacts first, then from the account's
[correspondents](compose-and-drafts.md#address-suggestions), without repeats.

Contacts `Alice Doe <alice@example.org>`; correspondents `alice@example.org`, `alan@example.net` →
`Alice Doe <alice@example.org>`, then `alan@example.net`.
