# Install

This puts Eigenpost on one machine, behind HTTPS, at `webmail.example.com`, with the admin app at
`admin.example.com`, for mailboxes on `mail.example.com`. Replace them with your own names.

## Compose commands

Every command passes the compose file and `--env-file .env.prod`. Compose reads every setting
from there and gives each service only its own. Set a shell alias once, for the engine you run:

```sh
# Docker
alias eigenpost='docker compose -f compose.prod.yaml --env-file .env.prod'

# Podman
alias eigenpost='podman compose -f compose.prod.yaml --env-file .env.prod'
```

The rest of the guide writes `eigenpost ...` for either. Without the alias, type the whole line. In a
checkout of the repository, its `make ... PROD=1` targets run the same commands with Docker.

## 1. Get the files

Four images hold the program, `ghcr.io/eigenpost/auth`, `webmail`, `admin` and `installer` (first-time setup),
always at the same version. The rest are a few files from the release you run. Download them from
the release tag, here `v0.5.1` (or take them from the release's source archive):

```sh
mkdir -p /opt/eigenpost && cd /opt/eigenpost
base=https://raw.githubusercontent.com/eigenpost/eigenpost/v0.5.1
curl -fsSLO "$base/compose.prod.yaml"
curl -fsSLO "$base/.env.prod.example"
curl -fsSLO "$base/backend/eigenpost.example.yaml"
mkdir -p docker && curl -fsSL -o docker/Caddyfile "$base/docker/Caddyfile"   # only for the bundled Caddy
```

Run everything below from this folder. `compose.prod.yaml` mounts these from it:

| Path | Mounted into | What it needs |
|---|---|---|
| `.env.prod` | none: Compose reads it | Your settings; step 2. |
| `config/` | every service (read-only), `config` | `eigenpost.yaml`, and any brand images it names; step 2. A folder, not a file, so the `config` tool can replace the file. |
| `keys/` | `admin`, `setup` and their tools; `auth` and `webmail` (read-only) | `keyset.json`, made in step 3. Owned by user 65532. |
| `admin-keys/` | `admin`, `setup` and their tools | `admin-keyset.json` and a new install's `setup-code`, made at the first start. Owned by user 65532. |
| `auth-keys/` | `auth` | `access-token-key`, made at the first start. Owned by user 65532. |
| `docker/Caddyfile` | `caddy` | Only with `COMPOSE_PROFILES=caddy`. Unchanged, unless you put Cloudflare in front ([Network](network.md#behind-cloudflare-optional)). |

The database and Caddy's certificates live in named volumes (`pgdata`, `caddy-data`, `caddy-config`).

### From a checkout, with your own images

To run images you built, clone the repository, check out the release, and build them:

```sh
for s in auth webmail admin installer; do docker build -f docker/Dockerfile --build-arg SERVICE=$s -t eigenpost-$s:0.5.1 .; done
```

Then set `EIGENPOST_IMAGES=eigenpost-` in `.env.prod`. The tag must match `EIGENPOST_VERSION`.

## 2. Settings

```sh
cp .env.prod.example .env.prod
chmod 600 .env.prod
```

Fill in `.env.prod` ([every setting](configuration.md#environment-envprod)):

- `EIGENPOST_VERSION`: the release you downloaded the files from, without the `v` (`0.5.1`).
- `POSTGRES_PASSWORD`, `AUTH_DB_PASSWORD`, `WEBMAIL_DB_PASSWORD` and `ADMIN_DB_PASSWORD`: four different long random
  passwords, each from `openssl rand -hex 24`.
- `EIGENPOST_MASTER_KEY`: `openssl rand -base64 32`. Set it once and keep it.
- HTTPS, one of:
  - **Your own proxy:** leave `EIGENPOST_PUBLISH=127.0.0.1:8090` and `EIGENPOST_ADMIN_PUBLISH=127.0.0.1:8091`, or
    pick other free loopback ports.
  - **The bundled Caddy:** uncomment `COMPOSE_PROFILES=caddy` and set `EIGENPOST_SITE=webmail.example.com` and
    `EIGENPOST_ADMIN_SITE=admin.example.com`.
    Open ports 80 and 443 (443 over UDP too, for HTTP/3).

Then the operator file:

```sh
mkdir config
cp eigenpost.example.yaml config/eigenpost.yaml
```

Edit `config/eigenpost.yaml`. At least:

```yaml
servers:
  - domains: ["example.com"]
    imap:  {host: "mail.example.com", port: 993,  tls: "tls"}
    smtp:  {host: "mail.example.com", port: 465,  tls: "tls"}
    sieve: {host: "mail.example.com", port: 4190, tls: "starttls"}   # optional
admin:
  hosts: ["admin.example.com"]
trustProxy: ["172.16.0.0/12"]
```

Delete the example's other entries you don't use. [Configuration](configuration.md#operator-file-configeigenpostyaml)
explains each key. An unknown key or a bad value stops the services, and the log names the line.

## 3. The keyset

Stored passwords are sealed with the keys in `keys/keyset.json`. The services won't start without it.
The images run as user 65532, which must own the key folders:

```sh
mkdir -m 700 keys admin-keys auth-keys
sudo chown 65532:65532 keys admin-keys auth-keys              # Docker, or rootful Podman
podman unshare chown 65532:65532 keys admin-keys auth-keys    # rootless Podman instead
```

Pull the images and create the keyset:

```sh
eigenpost pull
eigenpost run --rm keys init --out /etc/eigenpost-keys/keyset.json
```

It prints two key ids, `raw <id>` and `primary <id>`. Keep them with your notes; [Keys](keys.md)
explains them. `init` refuses to overwrite a keyset that exists.

## 4. Start

```sh
eigenpost up -d
eigenpost logs -f auth webmail setup admin
```

`migrate` creates the database tables and exits, then the services start. The admin app logs `waiting for setup`
and stays quiet until step 6 is done; until then `setup` answers at its address. The logs are JSON; look for
`operator configuration loaded` and any `operator configuration:` warnings, such as open sign-in.

Check it answers:

```sh
curl -fsS http://127.0.0.1:8090/healthz     # the webmail: prints ok
curl -fsS http://127.0.0.1:8091/healthz     # setup, then the admin app: prints ok
```

With the bundled Caddy, skip to [step 6](#6-setup-and-first-sign-in).

## 5. Reverse proxy

Point the webmail's site at `EIGENPOST_PUBLISH` and the admin app's at `EIGENPOST_ADMIN_PUBLISH`. The proxy handles
HTTPS and HSTS; they set the pages' other headers, its content security policy included. For Caddy:

```caddyfile
webmail.example.com {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy 127.0.0.1:8090
}

admin.example.com {
	encode zstd gzip
	header Strict-Transport-Security "max-age=31536000"
	reverse_proxy 127.0.0.1:8091
}
```

Any other proxy must:

- pass the original `Host` header, and the client's address in `X-Forwarded-For`;
- not buffer the live update stream, `/api/v1/.../events` (nginx: `proxy_buffering off` on those
  paths, or the whole site);
- allow long-lived requests on that stream (nginx: a `proxy_read_timeout` of several minutes).

For nginx, the core of the webmail's site; the admin app's is the same with port 8091:

```nginx
location / {
    proxy_pass http://127.0.0.1:8090;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_buffering off;
    proxy_read_timeout 1h;
}
```

`trustProxy` in `config/eigenpost.yaml` must cover the address the proxy reaches them from, so
failed sign-ins are counted per real client. `172.16.0.0/12` covers Eigenpost's own network
(`EIGENPOST_SUBNET`, `172.30.0.0/24`), which is where the bundled Caddy, and with Docker a host proxy
through the published loopback ports, reach them from. More in [Network](network.md).

## 6. Setup and first sign-in

1. `curl -I https://webmail.example.com` shows a `content-security-policy` header and a certificate
   your browser trusts.
2. Print the setup code:

   ```sh
   sudo cat admin-keys/setup-code
   ```

   Open `https://admin.example.com/setup`, enter it, and go through the steps: where the mail is, the first
   administrator, who signs in with a mailbox address and its password, and who the server is for. Then the admin
   app takes setup's place, and that person signs in to it.
3. Open `https://webmail.example.com` and sign in. Eigenpost picks the mail server from `servers`, then
   `default`, then the domain's DNS.
4. Open a message, and send yourself one.

To skip setup, name the first administrator in `.env.prod` before the first start, with
`EIGENPOST_BOOTSTRAP_ADMIN_EMAIL=alice@example.com`. They become one when they first sign in to the webmail.

If sign-in fails with "Mail server not responding" and the mail server runs on this same machine, see
[Network](network.md#a-mail-server-on-the-same-machine).

## Podman notes

- The images are standard OCI images; `podman pull ghcr.io/eigenpost/webmail:0.5.1` needs no sign-in.
- `podman compose` runs an installed compose provider, `docker-compose` or `podman-compose`. The file
  uses `depends_on` conditions and `extra_hosts: host-gateway`; use a provider recent enough for both.
- Rootless Podman can't bind ports below 1024. The default `127.0.0.1:8090` is fine. The bundled Caddy
  on 80 and 443 needs rootful Podman, or `sysctl net.ipv4.ip_unprivileged_port_start=80`.
- `restart: unless-stopped` brings containers back only while Podman's restart service runs after a
  reboot: `systemctl --user enable podman-restart.service` for rootless, and `loginctl enable-linger`
  for the user.

## Next

- [Accounts](accounts.md): the access lists, password changes, "Forgot password?", invitations.
- [Backup](backup.md): set up the nightly dump before people rely on it.
