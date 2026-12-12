# External accounts

Mail services outside this install whose accounts people may use here: to sign in to Eigenpost, and to add as
another account. Google and Microsoft sign in through their own page (set up as in
[administration.md](administration.md), `providers`); the others sign in with the address and a password (often an
app password the service gives). Every service is on by default; an administrator can turn one off, or limit
what it may be used for.

## The services

| `service` | Name | Addresses | Through the service's page |
|---|---|---|---|
| `google` | Google | `gmail.com`, `googlemail.com`; any domain whose MX is Google's | yes, once set up |
| `microsoft` | Microsoft | `outlook`, `hotmail` or `live` with the endings in [accounts.md](accounts.md#recognising-an-address), `msn.com`; any domain whose MX is Microsoft's | yes, once set up |
| `yahoo` | Yahoo | `yahoo.com`, `ymail.com`, `rocketmail.com`, `yahoo.` + two-letter ending, `yahoo.co.xx`, `yahoo.com.xx` | no |
| `icloud` | iCloud | `icloud.com`, `me.com`, `mac.com` | no |
| `fastmail` | Fastmail | `fastmail.com`, `fastmail.fm` | no |
| `zoho` | Zoho | `zoho.com`, `zohomail.com`, `zoho.eu`, `zohomail.eu` | no |
| `aol` | AOL | `aol.com`, `aim.com` | no |
| `gmx` | GMX | `gmx.com`, `gmx.net`, `gmx.de`, `gmx.at`, `gmx.ch`, `gmx.us` | no |

Only Google and Microsoft are also recognised by MX (as in [accounts.md](accounts.md#recognising-an-address)); the
others by these domains alone. An address recognised as none of them is not an external account and nothing here
applies to it. A domain the operator gave a `servers` entry, or one of the bundled server's domains, is never an
external account.

### Test vectors

| Address | `service` |
|---|---|
| `alice@gmail.com`, `alice@Gmail.COM` | `google` |
| `alice@hotmail.co.uk`, `alice@live.nl` | `microsoft` |
| `alice@yahoo.com`, `alice@yahoo.fr`, `alice@yahoo.co.jp`, `alice@yahoo.com.br`, `alice@ymail.com` | `yahoo` |
| `alice@icloud.com`, `alice@me.com`, `alice@mac.com` | `icloud` |
| `alice@fastmail.fm` | `fastmail` |
| `alice@zohomail.eu` | `zoho` |
| `alice@aim.com` | `aol` |
| `alice@gmx.de` | `gmx` |
| `alice@yahoo.example.com`, `alice@notgmail.com`, `alice@example.com` (no MX at Google or Microsoft) | none |

## The setting

Each service is a `service:<name>` rule of the [`access`](access.md) setting. The `externalAccounts` key of earlier
releases (`{services: {<service>: {signIn, addAccount}}}`, or the earliest shape `{enabled, signIn: {mode,
domains}, addAccount}`, read as `signIn: enabled && mode != "none"`, `addAccount: enabled && addAccount`) is read
into those rules once, as in [access.md](access.md#older-values), and is no longer a setting.

A failed MX lookup (other than "no such domain") counts as no service, so DNS trouble never shuts anyone out.

The most specific rule decides. Turning one
off never removes an account already added; a person it now refuses to sign in is signed out on their next request,
as the rules do for everyone ([access.md](access.md#where-it-applies)).

## Where it applies

- **Sign-in options:** `GET /api/v1/auth/options` (no credentials) answers:
  `{forgotPassword, providers, signIn, addAccount}`. `providers` stays the services set up to sign in through
  their page (`["google", "microsoft"]` or fewer); `signIn` lists those of `providers` that may sign in here
  (always `[]` on the admin app); `addAccount` lists those of `providers` that may be added.
- **Sign-in screen:** shows only the buttons of `signIn`; one that can't be used here isn't shown at all (whether
  a service is set up or allowed is the administrator's business, shown in the admin app, not to people signing
  in). With none, there is no "or" line either. An address recognised for a provider not in `signIn` keeps the
  password field.
- **Add-account dialog:** a provider not in `providers` is disabled with "Not set up on this server"; one in
  `providers` but not in `addAccount`, with "Turned off by your administrator".
- **The server enforces it** whatever the page shows:
  - password sign-in (`POST /api/v1/auth/login`) for an address of a service that may not sign in:
    `401 invalid_credentials`, the answer the sign-in lists give;
  - `GET /api/v1/auth/providers/{provider}/start` with `intent=signin`, and its callback, for a provider that may not
    sign in: the callback's `/login?error=invalid_credentials` (start answers `302` there too);
  - adding an account of a service with `addAccount` false: `POST /api/v1/accounts` answers `403
    external_account_off` with `service`; provider `start` with `intent=add` or `switch` redirects to
    `/settings/accounts?error=external_account_off`. `reauth` of an account already added still works.
- Recognising a password address for these checks uses the domains above, and MX for Google and Microsoft only
  when that provider's rule could refuse it (so a default install asks no more DNS than today).

## The admin app

The admin app's addresses (`adminHosts`) take only password sign-in: there, `GET /api/v1/auth/options` answers
`signIn: []`, its sign-in page shows no Google or Microsoft buttons, and provider `start` with `intent=signin` (and
its callback) whose return host is an admin host redirects to `/login?error=invalid_credentials`. Adding accounts
is a webmail action and doesn't happen there.

## When the lists already decide

Replaced by [access.md](access.md): a service's rule decides only where no more specific rule covers the
address, and `GET /api/v1/auth/options` follows the rules as described there.

## Admin app

The services' rules are read and changed as `access` rules; the provider set-up routes stay as they are.
