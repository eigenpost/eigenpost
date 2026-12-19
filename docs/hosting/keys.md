# Keys

Mailbox passwords, two-factor secrets and the Web Push key are stored sealed by the keys in
`keys/keyset.json`. Each value is bound to its own database row, so a value copied elsewhere doesn't
open. The newest key, the primary, seals; older keys still open what they sealed. When the file
doesn't exist, the admin app makes it on its first start, as `init` below does, and logs that it did.

**Back the keyset up with the database.** A database without its keyset can't open any stored
password or two-factor secret: everyone would have to enter their passwords again.

The admin app's own secrets (the DNS provider's token, the certificate account, the passwords an import gave)
have a second keyset, `admin-keys/admin-keyset.json`, which the other services can't read. Back up that folder too.
Without this file those secrets are entered again; mail and sign-in go on.
The commands below act on both, and print the second's new key as `admin primary <id>`.

The admin app shows the keys under Settings and rotates them there: a new primary that seals from
then on, with no restart, and every stored value re-sealed in the background. The other services read the new key
from the file the first time they need it. That writes the files, so the admin app needs both folders writable. The `keys` tool below does the same from the command
line. Its output carries key ids and counts, never a key or a value.

| Task | Command |
|---|---|
| Create the first keyset (once) | `eigenpost run --rm keys init --out /etc/eigenpost-keys/keyset.json` |
| Add a key that seals from now on | `eigenpost run --rm keys add`, then `eigenpost restart auth webmail admin` |
| Re-seal everything under the primary | `eigenpost run --rm keys rotate` |
| Remove an old key | `eigenpost run --rm keys retire <id>`, then `eigenpost restart auth webmail admin` |

From a checkout, with Docker: `make keys-init PROD=1`, `make keys-add PROD=1`, `make keys-rotate PROD=1`,
`make keys-retire ID=<id> PROD=1`.

## Init

`init` writes a keyset of two keys, `EIGENPOST_MASTER_KEY` as the old key and a new primary, and prints
both ids:

```
raw 1234567890
primary 2345678901
```

It refuses if the file exists. The `keys` folder must belong to the image's user, 65532
([Install](install.md#3-the-keyset)).

## Changing keys

Do it while Eigenpost runs; nobody is signed out.

1. `eigenpost run --rm keys add`, and note the new primary id. Restart the services, so new values use it.
2. `eigenpost run --rm keys rotate`. It prints, per stored column, how many values it re-sealed and how
   many were already current. A value changed meanwhile is counted, not overwritten; one no key opens
   is reported as unreadable and stays until that person enters their password again. Safe to run
   again.
3. `eigenpost run --rm keys retire <old id>`, and restart the services.

`retire` refuses the primary key, and any key a stored value still uses, and says where. Rotate first.
The first keyset's `raw` key can be retired the same way once a rotation has re-sealed everything.

Take a [backup](backup.md) of the keyset before and after each change.
