# Upgrading

Each release publishes `ghcr.io/eigenpost/auth`, `webmail` and `admin` at its version and moves `latest`. Pin the version in
`EIGENPOST_VERSION`, so the machine changes only when you say. Read the release notes first.
The admin app's Overview says when a new version is out, and each administrator gets one mail about it
(Settings › Admin app › Updates turns the check off).

## Upgrade

1. Dump the database ([Backup](backup.md#dump-the-database)) and keep it until the new version has run
   for a while. It is the only way back.
2. If the release notes say `compose.prod.yaml` or `.env.prod.example` changed, download the new
   `compose.prod.yaml` from the release tag, as in [Install](install.md#1-get-the-files), and compare
   the new `.env.prod.example` and `eigenpost.example.yaml` with your copies for new settings.
3. Set `EIGENPOST_VERSION=0.5.1` in `.env.prod`.
4. Pull and start:

   ```sh
   eigenpost pull
   eigenpost up -d
   ```

`migrate` runs that version's migrations before the services start. If one fails, they don't
start, and `eigenpost logs migrate` says why. Sessions survive, so people stay signed in. A tab left open
across the upgrade keeps working, and asks for a reload when it needs a file the upgrade replaced.

## To 0.10 with the bundled mox

0.10 goes with the mox build that has system mailboxes and send keys. That build can't carry passwords
over from a server mox replaced: anyone still signing in that way needs a new password.

1. Before the upgrade, list the mailboxes with no mox password yet. In the admin app, each gets a
   set-password link (Access tab), or becomes a system mailbox with a send key when software sends from it.
2. Take `LegacyAuth` and `AuthPlainOnly` out of `mox.conf`: the new build doesn't start with them.
3. Upgrade mox and the webmail together, then send the links and put the send keys into the software.

CRAM-MD5 is gone. A mail app set to it signs in with the normal password, over TLS.

## To 0.12: signing in with tokens

0.12 goes with [Eigenpost's mox](https://github.com/eigenpost/mox) `v0.0.15-eigenpost.3` or later, which has the
identity service. With it, Eigenpost keeps no password for mailboxes on the bundled server.

If the [install script](server.md) set your server up, run it again instead of the steps below.

**Check the connection first.** mox takes tokens over TLS, or without TLS from the same machine on a listener with
`NoRequireSTARTTLS`. If the webmail's `bundled` entries say `tls: none` and mox runs anywhere else, or is older than
`v0.0.15-eigenpost.3`, set up TLS before step 3: mox would refuse the tokens after the stored passwords are gone, and
nobody could sign in. Importing a mailbox needs the same.

1. Back up mox (`mox backup` to a folder outside its data) and the webmail's database.
2. Make the webmail a client at mox: `mox config identity client add eigenpost-webmail "Eigenpost webmail"`. It
   prints the secret once; put it in `.env.prod` as `EIGENPOST_IDENTITY_CLIENT_SECRET`.
3. Add `identity` to the `bundled` block of the operator file, with the URL of the listener that serves mox's admin
   pages, `/identity/` instead of `/admin/`, and `clientId: eigenpost-webmail`.
4. Upgrade mox and the webmail together. Each account moves at its next use: its stored password is traded for
   tokens once and deleted. Nobody signs in again; an account whose stored password the server already refuses
   asks for the password, as before.

Passwords keep working for mail apps. To go back, restore the previous images and files; moved accounts then ask
for their password once.

Once upgraded, open a domain in the admin app, then System addresses, and choose **Set up on all domains**. It gives
every domain its `postmaster@`, `abuse@` and `noreply@`; nothing already there changes. New domains get them by
themselves.

## To 0.14: one name everywhere

0.14 stores everything under the name Eigenpost: cookies, browser storage, the filter script, the mox web
handlers, the classes in sent mail. It reads no name it stored before, so once, for everyone:

- everyone signs in again, and push is turned on again on each device;
- settings kept only on a device go back to their defaults;
- quotes in mail sent before 0.14 show in full instead of folded;
- assistants connect again, with new secrets.

The road is by hand, in one sitting, for installs made before 0.14:

1. Back up mox (`mox backup`), its config folder, and the webmail's database.
2. Stop the webmail.
3. In mox's `domains.conf`, rename the web handler of the mail host to `eigenpost`, and each admin host's to
   `eigenpost-admin-<host>`. mox reloads the file.
4. For each account whose filters the webmail wrote, rename that filter script to `eigenpost` over ManageSieve,
   and rename its `# …:` marker lines the same way; keep it active.
5. Remove the assistant connections; their apps register again when they reconnect.
6. Start 0.14.

Going back: restore the backup's mox config and database, and the previous image.

## To 0.15: scheduled mail and trusted senders on mox

0.15.0 goes with [Eigenpost's mox](https://github.com/eigenpost/mox) `v0.0.15.5`, 0.15.1 with `v0.0.15.6`. Upgrade
them together; if the [install script](server.md) set your server up, run the 0.15 script again instead.

When 0.15 starts, it hands the waiting scheduled messages of everyone on the bundled mox to mox's queue, so they
go out even with the webmail stopped, and moves their trusted senders to their mailbox. Someone whose sign-in has
run out is moved when they next sign in. A restart picks up where it stopped.
The webmail's database keeps its copies, so going back to 0.14 still works.

The admin app's DNS page, under Settings, shows how many of your records are in place. Without a DNS provider it
gives each zone as a zone file to import at your DNS host. To have Eigenpost publish the records and order
certificates (wildcards included), choose **Connect a provider**: Cloudflare, Hetzner Cloud, Route 53,
DigitalOcean, deSEC, or your own DNS server over RFC 2136. **Check** tries the key before anything is saved. The
install script takes the same with `--dns <provider>`; see [Configuration](configuration.md#dns).

## To 0.16: contacts and system mail on mox

0.16 goes with [Eigenpost's mox](https://github.com/eigenpost/mox) `v0.0.15.8`. Upgrade them together; if the
[install script](server.md) set your server up, run the 0.16 script again instead. Upgrade from 0.15.

When 0.16 starts, it copies the contacts of everyone on the bundled mox to their mailbox's address book; someone
whose sign-in has run out is moved when they next use their contacts. The webmail's database keeps its copies, so
going back to 0.15 still works. Eigenpost's own mail (reset links, invitations, codes, notices) is then made and
sent by mox, in each brand's look.

0.16 no longer reads these, and says so in its log when they are still set: `EIGENPOST_IMAP_POOL`,
`EIGENPOST_IMAP_POOL_MAX`, `EIGENPOST_IMAP_POOL_IDLE`, `EIGENPOST_LIVE_POLL_INTERVAL`,
`EIGENPOST_LIVE_RECOVERY_WINDOW`, and the operator file's `signin`, `addAccount` and `externalAccounts` lists.
Since 0.14 the admin app's Access page keeps those rules; remove the old entries when convenient.

## To 0.17: DANE and update notices

0.17 goes with [Eigenpost's mox](https://github.com/eigenpost/mox) `v0.0.15.9`, which writes the new-version mail.
Upgrade them together; if the [install script](server.md) set your server up, run the 0.17 script again instead.
Upgrade from 0.16. The admin app then checks GitHub for a new Eigenpost release once a day; turn that off under
**Admin app › Updates** in the admin app.

If the [install script](server.md) set your server up, its 0.17 run gives mox two fixed host keys, RSA 2048 and
ECDSA P-256 (`HostPrivateKeyFiles` under the public listener in `mox.conf`, the files in `mox/config/hostkeys/`),
taken from the certificates mox already has. mox requests its certificates with them from then on, so the TLSA
records stay right across renewals. Going back restores `mox.conf` without them.

Nothing changes for a domain that isn't DNSSEC-signed: mox lists no TLSA record for it, and its DNS tab in the admin
app says DANE needs DNSSEC first. Once you sign the domain at its DNS host, its records include the TLSA records for
the mail host (`_25._tcp.<mail host>`), one per key; with a DNS provider connected, **Fix** publishes them.

Without the install script: run `mox config ensureacmehostprivatekeys`, put the `HostPrivateKeyFiles` it prints
under the public listener's `ACME:` line, and restart mox.

Nothing rotates the keys. To replace one: make the new key, publish its TLSA record beside the old one, wait for the
old record's TTL to pass, then name the new key in `HostPrivateKeyFiles` and restart mox. Remove the old record once
mox has renewed its certificate with the new key.

## To 0.18: Gmail and Outlook features

0.18 needs no new mox (`v0.0.15.10`). Upgrade from 0.17; if the [install script](server.md) set your server up, run
the 0.18 script again instead.

Auto-reply, filters and contacts on Google and Microsoft accounts work through the provider's API, asked for the
first time each is used. Add to your apps before people use them (the admin app's **Sign-in providers** page
lists them too):

- **Google:** enable the Gmail API and the Google Contacts CardDAV API, and add the scopes
  `https://www.googleapis.com/auth/gmail.settings.basic` and `https://www.googleapis.com/auth/carddav`.
- **Microsoft:** add the delegated Graph permissions `MailboxSettings.ReadWrite` and `Mail.ReadBasic`. Neither
  needs admin consent.

Without them the features stay off with their reason, and mail works as before.

## To 0.19: the admin's own keys

0.19 goes with [Eigenpost's mox](https://github.com/eigenpost/mox) `v0.0.15.11`. Upgrade them together; if the
[install script](server.md) set your server up, run the 0.19 script again instead. Upgrade from 0.18.

At each start the webmail gets a key of its own from mox, in place of mox's admin password, which only the admin app
uses then. The key reads domains and mailboxes, makes mailboxes for invitations, sets forgotten passwords and changes
junk settings, and nothing else. With an older mox, the log says that the webmail uses the admin password instead.

The first start makes a second keyset, `keys/admin-keyset.json`, and seals the DNS token, the certificate
account and the import passwords with it. The `keys` folder must be writable for the backend; where it isn't, the log
says so and the one keyset goes on sealing everything. Back up the whole `keys` folder afterwards. 0.18 can't
open what was moved, so going back needs the dump from before, as below.

## To 1.0

1.0 is a new major version: one service becomes three (auth, the webmail and the admin app), and the `eigenpost`
command takes the place of running the install script again. It doesn't upgrade by itself. These steps are for a
server the [install script](server.md) set up, on 0.19; from an older version, go to 0.19 first.

1. **Check two things.** If `/opt/eigenpost/compose.override.yaml` changes the service `backend`, give `auth`,
   `webmail` and `admin` what they need there instead, and take `backend` out. Ports 8091 and 8092 on `127.0.0.1` must
   be free: `ss -ltn | grep -E ':(8091|8092) '` prints nothing when they are.
2. **Copy a backup off the server** ([Backup](backup.md)). The upgrade makes its own snapshot too, but keeps it there.
3. **Get the command.** This changes nothing in the install:

   ```sh
   curl -fsSL https://github.com/eigenpost/eigenpost/releases/latest/download/install.sh | sh
   ```

   If the install isn't in `/opt/eigenpost`, end the line with `sh -s -- --dir <folder>`.
4. **Upgrade.** Mail waits for a few minutes; other servers send it again.

   ```sh
   eigenpost upgrade --major
   ```

People stay signed in. A failed upgrade puts 0.19 back by itself; `eigenpost rollback` does it later, without the mail
that came in since, which it keeps beside the install.

## Going back

Migrations only move forward, and an older version's `migrate` refuses a database a newer one has changed,
so the stack won't start on the old version alone. Go back with the dump from step 1:

1. Set `EIGENPOST_VERSION` back to the release you came from in `.env.prod`, and put back that release's `compose.prod.yaml` if you
   replaced it.
2. [Restore](backup.md#restore) the dump. Restoring drops the database first, which also removes what
   the newer migrations added.
3. `eigenpost pull` and `eigenpost up -d`.

Mail is untouched. What changed in Eigenpost since the dump is lost, such as new settings, contacts or
sign-ins; people who signed in since may need to sign in again.

A migration that fails halfway leaves the database marked dirty, and `migrate` refuses to run again.
Go back the same way.
