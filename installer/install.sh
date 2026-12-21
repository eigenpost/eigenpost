#!/bin/sh
# Installs Eigenpost on one fresh Linux server: the mox mail server, the webmail, the admin app, auth
# and their database, and setup, which runs in the browser once and is gone. mox owns ports 80 and 443 itself, gets its certificates over ACME, and forwards the
# mail host's web requests to the webmail and the admin hosts' to the admin app, on the loopback interface.
#
# Run as root. It asks three things, the mail domain, the mail host and the admin app's host, or takes
# them as flags:
#   sh install.sh --domain example.com [--mail-host mail.example.com] [--dir /opt/eigenpost]
#                 [--admin-host admin.example.com] [--ip 192.0.2.10] [--public-ip 198.51.100.7] [--yes]
# At the end it prints the DNS records and a one-time setup link; the browser does the rest (the first
# administrator and who may sign in).
#
# With a DNS provider's API token, the records are published instead of printed:
#   EIGENPOST_DNS_TOKEN=... sh install.sh --dns cloudflare --domain example.com
#
# An unattended install names the administrator outright and skips the browser setup:
#   sh install.sh --yes --domain example.com --admin alice@example.com [--admin-host admin.example.com]...
#
# For mail that is kept elsewhere, the webmail and the admin app alone, without mox; Caddy does the HTTPS,
# or the web server already there (--own-proxy):
#   sh install.sh --webmail-only [--webmail-host webmail.example.com] [--admin-host admin.example.com]
#
# Other web sites on this server keep working through mox's web server, which now owns 80 and 443:
#   --forward webmail.example.net=http://127.0.0.1:8888   forwarded to a service on this machine
#   --redirect www.example.com=https://example.org/       redirected elsewhere
# They are kept in sites.conf in the install folder; a re-run keeps them and adds the ones it is given.
#
# Running it again upgrades: it pulls this release's versions and restarts, and keeps every
# file it generated before, so mailboxes, mail, users and settings stay. An --admin-host given on a
# re-run is added to the ones already there.
#
# For tests, these environment variables replace the real internet:
#   EIGENPOST_ACME_DIRECTORY   the certificate authority's ACME directory (default Let's Encrypt)
#   EIGENPOST_EXTRA_CA         a PEM file of extra certificate authorities mox and the webmail trust
#   EIGENPOST_AUTH_IMAGE, EIGENPOST_WEBMAIL_IMAGE, EIGENPOST_ADMIN_IMAGE, EIGENPOST_INSTALLER_IMAGE
#                              the images to run instead of this release's
#   EIGENPOST_MOX_IMAGE        the mox image to run instead of the pinned one
#   EIGENPOST_RESOLVER_IMAGE   the resolver image to run instead of the pinned one
#   EIGENPOST_PORT25_CHECK     host[:port] the outbound port 25 check connects to
#   EIGENPOST_START_TIMEOUT    seconds the install waits for mox and the webmail to answer (default 120),
#                              so a test of a webmail that never starts fails in seconds
#   EIGENPOST_FIRST_TIME_SENDER_DELAY  how long mox holds mail from a first-time sender (mox: 15s),
#                              so a test does not wait it out on every new sender
#   EIGENPOST_RESOLVER_FORWARD a test network's DNS server: mox's resolver asks it, and checks no
#                              DNSSEC signatures, instead of asking the internet's and checking them

set -eu

# mox drops root after binding its ports; this numeric user owns its files. A number, so the host needs
# no matching account.
MOX_UID=50025

ACME_DIRECTORY=${EIGENPOST_ACME_DIRECTORY:-https://acme-v02.api.letsencrypt.org/directory}
EXTRA_CA=${EIGENPOST_EXTRA_CA:-}
PORT25_CHECK=${EIGENPOST_PORT25_CHECK:-gmail-smtp-in.l.google.com}
FIRST_TIME_SENDER_DELAY=${EIGENPOST_FIRST_TIME_SENDER_DELAY:-}
case $FIRST_TIME_SENDER_DELAY in
'' | [0-9]s | [0-9][0-9]s) ;;
*)
	printf 'install: EIGENPOST_FIRST_TIME_SENDER_DELAY must be seconds, as 0s or 15s\n' >&2
	exit 2
	;;
esac
START_TIMEOUT=${EIGENPOST_START_TIMEOUT:-120}
case $START_TIMEOUT in
'' | *[!0-9]*)
	printf 'install: EIGENPOST_START_TIMEOUT must be a number of seconds\n' >&2
	exit 2
	;;
esac

DOMAIN=
MAIL_HOST=
# --webmail-only: the webmail in front of mail that is kept elsewhere, without mox and its resolver.
WEBMAIL_ONLY=
WEBMAIL_HOST=
# --own-proxy: a web server already on this machine gives the webmail its HTTPS.
OWN_PROXY=
# --add and --remove: the part named.
ADD_PART=
REMOVE_PART=
ADMIN_HOSTS=
ADMIN=
# The web sites given as flags, one "kind|host|URL" word each.
NEW_SITES=
# Set by --dir; /opt/eigenpost otherwise.
DIR=
IPS=
PUBLIC_IP=
ASSUME_YES=
ROLLBACK=
DNS_PROVIDER=
# The DNS provider's API token, taken from the environment only, so it is never in a process's
# arguments; compose then reads it from .env alone.
DNS_TOKEN=${EIGENPOST_DNS_TOKEN:-}
unset EIGENPOST_DNS_TOKEN
# Which parts run is .env's to say.
unset COMPOSE_PROFILES
FAILED_BECAUSE=

T=$(printf '\t')

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
die() {
	FAILED_BECAUSE=$*
	printf 'install: %s\n' "$*" >&2
	exit 1
}

usage() {
	cat <<'EOF'
Usage: install.sh [--domain example.com] [--mail-host mail.example.com] [--dir /opt/eigenpost]
                  [--ip ADDRESS[,ADDRESS]] [--public-ip ADDRESS] [--yes]
                  [--admin alice@example.com] [--admin-host admin.example.com]...
                  [--forward host=http://127.0.0.1:PORT]... [--redirect host=https://other.example/]...
                  [--dns PROVIDER]
       install.sh --webmail-only [--webmail-host webmail.example.com] [--admin-host admin.example.com]...
                  [--own-proxy] [--dir /opt/eigenpost] [--yes]
       install.sh --remove admin | --add admin [--dir /opt/eigenpost] [--yes]
       install.sh --rollback [--dir /opt/eigenpost] [--yes]

  --domain      the first mail domain
  --mail-host   the mail server's host name (default mail.<domain>); the webmail answers there
  --dir         where everything is kept (default /opt/eigenpost)
  --ip          the addresses mox listens on for the internet (default: this server's outgoing ones)
  --public-ip   the public address, when the server sits behind a one-to-one NAT
  --yes         never ask; fail when an answer is missing

  --admin-host  a host name for the admin app, on any domain (default admin.<domain>); repeat for
                more. On a re-run, each one given is added to those already there

For mail you keep somewhere else (another mail server, or Gmail):

  --webmail-only  install the webmail and the admin app without a mail server. The setup link asks
                  where the mail is. The flags for the mail server don't go with it
  --webmail-host  the webmail's host name
  --own-proxy     a web server already on this machine (nginx, Caddy, Traefik) does HTTPS and passes
                  both hosts on. Without it the install brings its own, on ports 80 and 443

On an install that is there:

  --remove admin  stop the admin app and take it off this server. Its settings stay, and people go on
                  using the webmail. Until it is back nothing checks for new versions, renews
                  certificates proved through DNS or clears old records
  --add admin     bring it back

Without --admin, the install prints a one-time setup link, and the first administrator and who may sign
in are set in the browser. For an unattended install:

  --admin       the administrator's address in the domain; it becomes the first mailbox, with a
                password printed once, and the browser setup is skipped. A new install only

Other web sites on this server, served through mox, which owns ports 80 and 443 (each gets its
certificate through mox and its DNS record printed at the end):

  --forward     host=URL: forward the host's requests to a web server, usually one on this machine
                (http://127.0.0.1:8888). It gets the original Host header and the client's address in
                X-Forwarded-For. Repeat for more
  --redirect    host=URL: redirect the host's requests. https://other.example/ keeps the path
                (/a?b goes to https://other.example/a?b); a URL with a path sends every request
                there. Repeat for more

The DNS records are printed at the end to set at your DNS provider, or published through its API:

  --dns         cloudflare, hetzner, route53, digitalocean, desec or rfc2136: publish every missing
                record through the provider. Its secret goes in the environment as EIGENPOST_DNS_TOKEN:
                an API token limited to DNS, Route 53's secret access key, or rfc2136's TSIG key
                (base64). Its settings too: route53 takes EIGENPOST_DNS_ACCESS_KEY_ID and
                EIGENPOST_DNS_REGION (default us-east-1); rfc2136 takes EIGENPOST_DNS_SERVER
                (host:port), EIGENPOST_DNS_KEY_NAME and EIGENPOST_DNS_KEY_ALGORITHM (default
                hmac-sha256). Records already there with another value are listed and left alone; fix
                them in the admin app's domain health. A re-run keeps it, and publishes what a new
                admin host or site needs

Without --dns, the records are also written as zone files in the install folder's dns/, to import at
your DNS host.

Sites are kept in sites.conf in the install folder. A re-run keeps them, adds the ones it is given,
and changes a host given again. The mail host and the admin app's hosts can't be sites.

A re-run upgrades. Before it changes anything it saves a snapshot in backups/ in the install folder
(settings and files, image versions, the database, mox's mail data; the last 3 are kept), and a
failed upgrade puts it back by itself.

  --rollback    put the last snapshot back after an upgrade that went wrong later: image versions,
                settings and files, database and mail data. Mail and changes since then are not in
                the server it puts back; what it replaces is kept. Asks first, unless --yes
EOF
}

while [ $# -gt 0 ]; do
	case $1 in
	--domain) DOMAIN=${2:-}; shift 2 ;;
	--admin) ADMIN=${2:-}; shift 2 ;;
	--mail-host) MAIL_HOST=${2:-}; shift 2 ;;
	--webmail-only) WEBMAIL_ONLY=1; shift ;;
	--webmail-host) WEBMAIL_HOST=${2:-}; shift 2 ;;
	--own-proxy) OWN_PROXY=1; shift ;;
	--add) ADD_PART=${2:?--add needs a part}; shift 2 ;;
	--remove) REMOVE_PART=${2:?--remove needs a part}; shift 2 ;;
	--admin-host) ADMIN_HOSTS="$ADMIN_HOSTS ${2:-}"; shift 2 ;;
	--forward | --redirect)
		case ${2:-} in
		*=*) ;;
		*) die "$1 takes host=URL, as in $1 www.example.com=https://example.org/" ;;
		esac
		# The full check comes later; this keeps the list's words whole.
		case $2 in
		*[!A-Za-z0-9._~:/%=-]*) die "$1 $2: only letters, digits and . _ ~ : / % - are allowed" ;;
		esac
		NEW_SITES="$NEW_SITES ${1#--}|${2%%=*}|${2#*=}"
		shift 2
		;;
	--dir) DIR=${2:-}; shift 2 ;;
	--ip) IPS=$(printf '%s' "${2:-}" | tr ',' ' '); shift 2 ;;
	--public-ip) PUBLIC_IP=${2:-}; shift 2 ;;
	--yes | -y) ASSUME_YES=1; shift ;;
	--rollback) ROLLBACK=1; shift ;;
	--dns) DNS_PROVIDER=${2:-}; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown option: $1" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root: it writes $DIR and serves ports 80 and 443"

DIR=${DIR:-/opt/eigenpost}
# Absolute, as compose records the folder it ran from, by which the install's containers are found.
if [ -d "$DIR" ]; then DIR=$(cd "$DIR" && pwd); fi

SRC=$(cd "$(dirname "$0")" && pwd)
[ -f "$SRC/compose.yaml" ] || die "compose.yaml must sit beside install.sh"

# Eigenpost's own images are this release's: scripts/bundle.sh writes its version in VERSION, which a
# checkout of the source hasn't got.
VERSION=
[ ! -f "$SRC/VERSION" ] || VERSION=$(cat "$SRC/VERSION")
# The image of Eigenpost's service $1, "" without a version.
own_image() { [ -z "$VERSION" ] || printf 'ghcr.io/eigenpost/%s:%s' "$1" "$VERSION"; }
AUTH_IMAGE=${EIGENPOST_AUTH_IMAGE:-$(own_image auth)}
WEBMAIL_IMAGE=${EIGENPOST_WEBMAIL_IMAGE:-$(own_image webmail)}
ADMIN_IMAGE=${EIGENPOST_ADMIN_IMAGE:-$(own_image admin)}
INSTALLER_IMAGE=${EIGENPOST_INSTALLER_IMAGE:-$(own_image installer)}

# The others are pinned in images/Dockerfile, one FROM line per image, so that Dependabot finds them and
# proposes newer releases; nothing builds it.
PINS=$SRC/images/Dockerfile
[ -f "$PINS" ] || die "images/Dockerfile must sit beside install.sh: it pins the versions to run"
# The image of the FROM line named $1 (its "AS" name), which must appear exactly once.
pin() {
	[ "$(grep -c "^FROM [^ ]* AS $1\$" "$PINS")" = 1 ] ||
		die "images/Dockerfile must pin the $1 image once, as: FROM <image>:<tag> AS $1"
	sed -n "s/^FROM \([^ ]*\) AS $1\$/\1/p" "$PINS"
}
MOX_IMAGE_PIN=$(pin mox)
POSTGRES_IMAGE_PIN=$(pin postgres)
RESOLVER_IMAGE_PIN=$(pin resolver)
PROXY_IMAGE_PIN=$(pin proxy)

# --- The container engine -------------------------------------------------------------------------

if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
	ENGINE=docker
elif command -v podman >/dev/null 2>&1 && podman info >/dev/null 2>&1; then
	ENGINE=podman
else
	die "no running Docker or Podman found; install one first"
fi
"$ENGINE" compose version >/dev/null 2>&1 || die "$ENGINE compose is not available; install the compose plugin"

compose() {
	# The operator's own additions, kept across runs, as `docker compose` in the folder reads them too.
	if [ -f "$DIR/compose.override.yaml" ]; then
		"$ENGINE" compose --project-directory "$DIR" -f "$DIR/compose.yaml" -f "$DIR/compose.override.yaml" --env-file "$DIR/.env" "$@"
	else
		"$ENGINE" compose --project-directory "$DIR" -f "$DIR/compose.yaml" --env-file "$DIR/.env" "$@"
	fi
}

# --- Answers --------------------------------------------------------------------------------------

# The value of $1 in environment file $2.
file_value() { sed -n "s/^$1=//p" "$2" | tail -n 1; }
# A value already in the install's .env wins over a question: a re-run asks nothing.
env_value() {
	[ -f "$DIR/.env" ] || return 0
	file_value "$1" "$DIR/.env"
}

# Sets $1 to $2 in the install's .env: in its line, or at the end under the comment $3 when it is new there.
# The value goes through the environment, so a secret is never in a process's arguments.
set_env_value() {
	if grep -q "^$1=" "$DIR/.env"; then
		LINE="$1=$2" awk -v start="$1=" 'index($0, start) == 1 { print ENVIRON["LINE"]; next } { print }' "$DIR/.env" >"$DIR/.env.new"
	else
		{
			cat "$DIR/.env"
			printf '\n# %s\n%s=%s\n' "$3" "$1" "$2"
		} >"$DIR/.env.new"
	fi
	mv "$DIR/.env.new" "$DIR/.env"
}

# --- Snapshots: what an upgrade can go back to ---------------------------------------------------

# Before an upgrade changes anything it saves, in backups/<UTC time>/: the install's own files
# (files/, mox's configuration as files/mox-config), the image each service ran (images), the webmail's
# database (webmail.dump) and its schema version (schema), and mox's data as mox itself backs it up while
# it runs, then verified (mox/data). A snapshot is whole once it has its "complete" file.
BACKUPS=$DIR/backups
SNAPSHOTS_KEPT=3
SNAPSHOT_FILES='.env compose.yaml Caddyfile sites.conf config keys admin-keys auth-keys'
# Each service's image, by its name in .env.
IMAGE_KEYS='MOX_IMAGE AUTH_IMAGE WEBMAIL_IMAGE ADMIN_IMAGE INSTALLER_IMAGE POSTGRES_IMAGE RESOLVER_IMAGE PROXY_IMAGE'
SNAP=
# Set once the snapshot is made: a failure from then on undoes the upgrade.
ARMED=
# Set once the new versions may have started.
STARTED=
# Where a restore puts what it replaces, and the name the replaced database keeps.
REPLACED=
ASIDE_DB=
PG=

now_stamp() { date -u +%Y%m%dT%H%M%SZ; }

# The running container of the install's service $1, found by the folder compose ran from.
running() {
	c=$("$ENGINE" ps -q --filter "label=com.docker.compose.project.working_dir=$DIR" \
		--filter "label=com.docker.compose.service=$1" | head -n 1)
	[ -n "$c" ] || c=$(compose ps -q "$1" 2>/dev/null | head -n 1)
	printf '%s' "$c"
}

# Starts the database when it isn't running and waits, two minutes at most, until it answers; PG is its
# container then.
postgres_ready() {
	PG=$(running postgres)
	[ -n "$PG" ] || compose up -d --no-deps postgres >/dev/null || return 1
	tries=0
	while :; do
		PG=$(running postgres)
		if [ -n "$PG" ] && "$ENGINE" exec "$PG" pg_isready -q -h 127.0.0.1 >/dev/null 2>&1; then
			return 0
		fi
		tries=$((tries + 1))
		[ "$tries" -lt 60 ] || return 1
		sleep 2
	done
}
# A setting of the database container's environment: its user and database are named there.
pg_env() { "$ENGINE" exec "$PG" printenv "$1"; }
# psql on the database $1 with the SQL on stdin, as the database's user.
pg_sql() {
	"$ENGINE" exec -i "$PG" psql -v ON_ERROR_STOP=1 -q -t -A -U "$(pg_env POSTGRES_USER)" -d "$1"
}
# The webmail's schema version as its migrate keeps it ("27|f": version, dirty), or "unknown".
schema_version() {
	if db=$(pg_env POSTGRES_DB) && v=$(echo 'SELECT version, dirty FROM schema_migrations;' | pg_sql "$db") && [ -n "$v" ]; then
		printf '%s\n' "$v"
	else
		echo unknown
	fi
}

# Kilobytes free where $1 is.
free_kb() { df -Pk "$1" | awk 'NR == 2 { print $4 }'; }
# Kilobytes the files under the folders given take, mail messages left out: a snapshot links those
# rather than copying them.
copied_kb() { find "$@" -type f ! -path '*/msg/*' -exec du -k {} + | awk '{ s += $1 } END { print s + 0 }'; }

# Copies mox's data folder $1 to $2, which must not exist. mox never changes a message file once
# written, so both copies share them; every other file is copied, so mox's writes reach one copy only.
copy_mox_data() {
	if ! cp -al "$1" "$2"; then
		say "Linking the message files failed (another file system?); copying them instead"
		rm -rf "$2"
		cp -a "$1" "$2"
		return
	fi
	# Listed first: the copies made below must not be listed themselves.
	list=$(find "$2" -type f ! -path '*/msg/*') || return 1
	printf '%s\n' "$list" | while IFS= read -r f; do
		[ -n "$f" ] || continue
		cp -p "$f" "$f.copy" || exit 1
		mv "$f.copy" "$f" || exit 1
	done
}

# The snapshots, oldest first; a whole one has its "complete" file.
snapshots() {
	for d in "$BACKUPS"/[0-9]*/; do
		if [ -f "${d}complete" ]; then printf '%s\n' "${d%/}"; fi
	done
}
# An image ref the snapshot $1 recorded for $2, one of IMAGE_KEYS; $3 = 3 for its image ID.
snapshot_image() { awk -v k="$2" -v f="${3:-2}" '$1 == k { print $f }' "$1/images"; }

snapshot_failed() {
	rm -rf "$SNAP" "$DIR/mox/data/tmp/eigenpost-snapshot-$stamp"
	die "could not make the snapshot an upgrade makes first: $1. Nothing was changed"
}

# Whether part $1 runs, as .env says.
has_profile() {
	case ",$(env_value COMPOSE_PROFILES)," in *",$1,"*) ;; *) return 1 ;; esac
}
# Whether snapshot $1 holds a mail server.
snapshot_has_mail() { [ -d "$1/files/mox-config" ]; }

# Saves what the upgrade is about to change. Stops the install when that can't be done.
snapshot() {
	step "Snapshot"
	# It holds the settings' secrets and the database: for root alone.
	umask 077
	stamp=$(now_stamp)
	SNAP=$BACKUPS/$stamp
	[ ! -e "$SNAP" ] || die "$SNAP is there already; run this again"
	# Room for the database's files, mox's except its messages, and the install's files, with 256 MB to
	# spare: an estimate, on the large side, since the dump is smaller than the database.
	set -- "$DIR/postgres" "$DIR/config" "$DIR/keys"
	[ -n "$WEBMAIL_ONLY" ] || set -- "$@" "$DIR/mox/data" "$DIR/mox/config"
	need=$(copied_kb "$@")
	mkdir -p "$BACKUPS"
	if [ -z "$WEBMAIL_ONLY" ] && [ "$(stat -c %d "$DIR/mox/data")" != "$(stat -c %d "$BACKUPS")" ]; then
		# The messages can't be linked across file systems, so they are copied too.
		need=$((need + $(du -sk "$DIR/mox/data" | cut -f 1)))
	fi
	need=$((need + 262144))
	free=$(free_kb "$BACKUPS")
	[ "$free" -ge "$need" ] ||
		die "not enough free disk space for the snapshot an upgrade makes before it changes anything: about $((need / 1024)) MB needed in $BACKUPS, $((free / 1024)) MB free. Make room (earlier snapshots are in $BACKUPS) and run this again. Nothing was changed"

	mkdir -p "$SNAP/files"
	for f in $SNAPSHOT_FILES; do
		[ -e "$DIR/$f" ] || continue
		cp -a "$DIR/$f" "$SNAP/files/$f" || snapshot_failed "copying $DIR/$f"
	done
	if [ -z "$WEBMAIL_ONLY" ]; then
		cp -a "$DIR/mox/config" "$SNAP/files/mox-config" || snapshot_failed "copying $DIR/mox/config"
	fi

	for key in $IMAGE_KEYS; do
		ref=$(env_value "$key")
		[ -n "$ref" ] || continue
		# An install behind a web server of its own names the proxy's image without having it.
		[ "$key" != PROXY_IMAGE ] || has_profile proxy || continue
		# Setup goes with the admin app.
		[ "$key" != INSTALLER_IMAGE ] || has_profile admin || continue
		id=$("$ENGINE" image inspect --format '{{.Id}}' "$ref") || snapshot_failed "the image $ref, which runs now, is not on this server"
		printf '%s %s %s\n' "$key" "$ref" "$id"
	done >"$SNAP/images"

	postgres_ready || snapshot_failed "the database did not answer"
	"$ENGINE" exec "$PG" pg_dump -U "$(pg_env POSTGRES_USER)" -d "$(pg_env POSTGRES_DB)" --format=custom \
		>"$SNAP/webmail.dump" </dev/null || snapshot_failed "dumping the webmail's database"
	[ "$(head -c 5 "$SNAP/webmail.dump")" = PGDMP ] || snapshot_failed "the database dump is not one"
	schema_version >"$SNAP/schema"
	say "Database: dumped, schema version $(cat "$SNAP/schema")"
	[ -n "$WEBMAIL_ONLY" ] || snapshot_mail

	date -u >"$SNAP/complete"
	say "Snapshot: $SNAP"

	# The last few are kept; one left unfinished by an interrupted run is never used, so it goes too.
	for d in "$BACKUPS"/[0-9]*/; do
		[ -d "$d" ] || continue
		if ! [ -f "${d}complete" ]; then
			rm -rf "${d%/}"
			say "Unfinished snapshot ${d%/} removed"
		fi
	done
	count=$(snapshots | wc -l)
	if [ "$count" -gt "$SNAPSHOTS_KEPT" ]; then
		snapshots | head -n $((count - SNAPSHOTS_KEPT)) | while IFS= read -r d; do
			rm -rf "$d"
			say "Snapshot $d removed: the last $SNAPSHOTS_KEPT are kept"
		done
	fi
}

# mox's part of the snapshot.
snapshot_mail() {
	# mox's own backup is consistent while it runs; copying its files then would not be. It writes where
	# mox can, in its data folder, where the messages are linked; from there it moves into the snapshot.
	mox=$(running mox)
	if [ -n "$mox" ]; then
		# A backup makes the spam filter of an account that has none yet, and mox before v0.0.15.12 copies it
		# unfinished: put back, it would refuse that account's mail. The next backup copies it whole.
		for a in "$DIR"/mox/data/accounts/*/; do
			[ -d "$a" ] || continue
			[ -f "${a}junkfilter.db" ] && continue
			"$ENGINE" exec "$mox" mox backup "/mox/data/tmp/eigenpost-snapshot-$stamp" </dev/null >/dev/null ||
				snapshot_failed "mox's backup of its data"
			rm -rf "$DIR/mox/data/tmp/eigenpost-snapshot-$stamp"
			break
		done
		"$ENGINE" exec "$mox" mox backup "/mox/data/tmp/eigenpost-snapshot-$stamp" </dev/null ||
			snapshot_failed "mox's backup of its data"
		mv "$DIR/mox/data/tmp/eigenpost-snapshot-$stamp" "$SNAP/mox" || snapshot_failed "moving mox's backup"
	else
		# A stopped mox: its files are as consistent as they get.
		mkdir "$SNAP/mox"
		copy_mox_data "$DIR/mox/data" "$SNAP/mox/data" || snapshot_failed "copying mox's data"
	fi
	"$ENGINE" run --rm --network none -v "$SNAP/mox/data:/snapshot" "$(env_value MOX_IMAGE)" \
		mox verifydata /snapshot </dev/null || snapshot_failed "mox's check of its backup found errors (above)"
	say "Mail: backed up by mox and verified"
}

# After an upgrade, the images earlier versions of this install's services left behind go: each one no
# container of the install uses and no kept snapshot can go back to. Without it every upgrade leaves a
# full set of images on the disk.
remove_old_images() {
	keep=$(
		snapshots | while IFS= read -r d; do awk '{ print $3 }' "$d/images"; done
		"$ENGINE" ps -aq --filter "label=com.docker.compose.project.working_dir=$DIR" |
			xargs -r "$ENGINE" inspect --format '{{.Image}}'
	)
	for key in $IMAGE_KEYS; do
		ref=$(env_value "$key")
		[ -n "$ref" ] || continue
		# Caddy's other images may be the operator's own.
		[ "$key" != PROXY_IMAGE ] || continue
		repo=${ref%%@*}
		case ${repo##*/} in *:*) repo=${repo%:*} ;; esac
		"$ENGINE" image ls --no-trunc --format '{{.ID}} {{.Repository}}:{{.Tag}}' "$repo"
	done | sort -u | {
		removed=0
		while read -r id name; do
			if printf '%s\n' "$keep" | grep -qxF "$id"; then continue; fi
			# A tag goes by its name, which removes the image with its last tag; an untagged one by its ID.
			case $name in *:\<none\>) target=$id ;; *) target=$name ;; esac
			if "$ENGINE" image rm "$target" >/dev/null 2>&1; then
				removed=$((removed + 1))
			else
				say "Old image $name kept: $ENGINE could not remove it"
			fi
		done
		[ "$removed" -eq 0 ] || say "Old images removed: $removed"
	}
}

# --- Putting a snapshot back ---------------------------------------------------------------------

# Each step returns 1 when it fails; restore_failed then says what is where.

# Stops every container of the install, whatever project it runs under.
stop_install() {
	ids=$("$ENGINE" ps -q --filter "label=com.docker.compose.project.working_dir=$DIR")
	if [ -n "$ids" ]; then printf '%s\n' "$ids" | xargs "$ENGINE" stop >/dev/null || return 1; fi
	compose stop >/dev/null 2>&1 || return 1
}
# Removes the install's containers whose service the compose file no longer names.
remove_unnamed_services() {
	named=$(compose config --services) || return 1
	"$ENGINE" ps -a --filter "label=com.docker.compose.project.working_dir=$DIR" \
		--format '{{.ID}} {{.Label "com.docker.compose.service"}}' |
		while read -r id service; do
			printf '%s\n' "$named" | grep -qx "$service" || "$ENGINE" rm -f "$id" >/dev/null || return 1
		done
}
# The install's files from snapshot $1, the keys too with $2 = keys (the keys go with the database). What
# they replace goes to $REPLACED.
put_back_files() {
	mkdir -p "$REPLACED" || return 1
	for f in $SNAPSHOT_FILES; do
		case $f in keys | *-keys) [ "${2:-}" = keys ] || continue ;; esac
		if [ -e "$DIR/$f" ]; then mv "$DIR/$f" "$REPLACED/$f" || return 1; fi
		if [ -e "$1/files/$f" ]; then cp -a "$1/files/$f" "$DIR/$f" || return 1; fi
	done
	# 0.19 looks for the admin's keys beside the others; the upgrade to 1.0 had moved them.
	if [ "${2:-}" != keys ] && [ ! -e "$1/files/admin-keys" ] && [ -f "$DIR/admin-keys/admin-keyset.json" ]; then
		mv "$DIR/admin-keys/admin-keyset.json" "$DIR/keys/admin-keyset.json" || return 1
	fi
}
put_back_mox_config() {
	mkdir -p "$REPLACED/mox" || return 1
	mv "$DIR/mox/config" "$REPLACED/mox/config" || return 1
	cp -a "$1/files/mox-config" "$DIR/mox/config"
}
# mox's data, with mox stopped. Each account's mailboxes then get a new UID validity: mail that came
# after the snapshot is gone, and IMAP clients, the webmail's among them, would otherwise take new
# messages for the ones they remember under the same numbers.
put_back_mail() {
	owner=$(stat -c %u:%g "$DIR/mox/data") || return 1
	mkdir -p "$REPLACED/mox" || return 1
	mv "$DIR/mox/data" "$REPLACED/mox/data" || return 1
	copy_mox_data "$1/mox/data" "$DIR/mox/data" || return 1
	# The backup's mark of the mox that made it; in a live data folder mox's next backup trips over it.
	rm -f "$DIR/mox/data/moxversion"
	for a in "$DIR"/mox/data/accounts/*/; do
		[ -d "$a" ] || continue
		account=$(basename "$a")
		compose run --rm --no-deps -T mox mox bumpuidvalidity "$account" </dev/null >/dev/null ||
			say "Could not renew the UID validity of $account; its mail apps may show stale messages until they are set up again"
	done
	chown -R "$owner" "$DIR/mox/data"
}
# Each image the snapshot $1 ran, under the name it ran by.
put_back_images() {
	while read -r key ref id; do
		[ -n "$id" ] || continue
		if [ "$("$ENGINE" image inspect --format '{{.Id}}' "$ref" 2>/dev/null)" = "$id" ]; then
			continue
		elif "$ENGINE" image inspect "$id" >/dev/null 2>&1; then
			"$ENGINE" tag "$id" "$ref" || return 1
		else
			say "$ref ($key) is no longer on this server; pulling it"
			"$ENGINE" pull "$ref" || return 1
		fi
	done <"$1/images"
}
# The webmail's database from snapshot $1, into a database of the same name. The one it replaces is
# kept under another name, ASIDE_DB.
put_back_database() {
	postgres_ready || return 1
	db=$(pg_env POSTGRES_DB) && user=$(pg_env POSTGRES_USER) || return 1
	case $db$user in
	"" | *[!A-Za-z0-9_]*) say "The database's name or user is not a plain name: $db, $user"; return 1 ;;
	esac
	ASIDE_DB=${db}_before_rollback_$(date -u +%Y%m%d%H%M%S)
	printf '%s\n' \
		"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$db' AND pid <> pg_backend_pid();" \
		"ALTER DATABASE \"$db\" RENAME TO \"$ASIDE_DB\";" \
		"CREATE DATABASE \"$db\" OWNER \"$user\";" | pg_sql postgres >/dev/null || return 1
	if "$ENGINE" exec -i "$PG" pg_restore -U "$user" -d "$db" --no-owner --no-acl --exit-on-error \
		--single-transaction <"$1/webmail.dump"; then
		return 0
	fi
	# The new database is empty after a failed single transaction; the old one takes its name again.
	printf '%s\n' "DROP DATABASE \"$db\";" "ALTER DATABASE \"$ASIDE_DB\" RENAME TO \"$db\";" | pg_sql postgres >/dev/null ||
		say "The database as it was is still named $ASIDE_DB"
	return 1
}
# What a service of the install answers at URL $1 on loopback; the host needs no tool for it, the
# database's image has one.
here() { compose exec -T postgres wget -q -O - "$1" </dev/null; }
# Starts the install from its files and waits, two minutes for each, until mox, the webmail and, from 1.0,
# the admin app answer.
start_install() {
	compose up -d --remove-orphans || return 1
	services=$(compose config --services) || return 1
	if printf '%s\n' "$services" | grep -qx mox; then
		tries=0
		until compose exec -T mox mox config account list >/dev/null 2>&1; do
			tries=$((tries + 1))
			[ "$tries" -lt 60 ] || return 1
			sleep 2
		done
	fi
	ports=8090
	if printf '%s\n' "$services" | grep -qx admin; then ports="8090 8091"; fi
	for port in $ports; do
		tries=0
		until here "http://127.0.0.1:$port/healthz" >/dev/null 2>&1; do
			tries=$((tries + 1))
			[ "$tries" -lt 60 ] || return 1
			sleep 2
		done
	done
}
restore_failed() {
	say "" >&2
	say "install: putting the snapshot back stopped at: $1." >&2
	say "  The snapshot is whole in $SNAP; what was replaced so far is in $REPLACED." >&2
	[ -z "$ASIDE_DB" ] || say "  The database as it was before is named $ASIDE_DB." >&2
	say "  Nothing was deleted. Fix the cause (see the output above and: $ENGINE compose -f $DIR/compose.yaml logs)," >&2
	say "  then run: sh install.sh --rollback --dir $DIR" >&2
	say "  By hand: stop everything; put the snapshot's files/ back in $DIR, files/mox-config as mox/config" >&2
	say "  and mox/data as mox/data; load webmail.dump into an empty database with pg_restore; start again." >&2
	exit 1
}
# The versions snapshot $1 ran, for the reports.
snapshot_versions() {
	printf 'webmail %s' "$(snapshot_image "$1" WEBMAIL_IMAGE)"
	if snapshot_has_mail "$1"; then printf ', mox %s' "$(snapshot_image "$1" MOX_IMAGE)"; fi
}

# A failed upgrade puts back what it changed. Files always; the database (and the keys with it) when a
# migration ran; mox's data when a different mox ran
# on it. Then the old versions start.
undo_upgrade() {
	step "Undoing the upgrade"
	reason=${FAILED_BECAUSE:-a step stopped with status $1; its output is above}
	say "The upgrade failed: $reason"
	REPLACED=$BACKUPS/replaced-$(now_stamp)
	if [ -z "$STARTED" ]; then
		# Nothing new has run: only files changed, and mox reloads its own when they change back.
		put_back_files "$SNAP" || restore_failed "putting the install's files back"
		# A service this upgrade added may have started on its own (the resolver does); the put-back
		# compose file doesn't name it, so it goes by its label.
		remove_unnamed_services || restore_failed "removing services the upgrade added"
		if snapshot_has_mail "$SNAP" && ! diff -r "$SNAP/files/mox-config" "$DIR/mox/config" >/dev/null 2>&1; then
			put_back_mox_config "$SNAP" || restore_failed "putting mox's configuration back"
			compose restart mox >/dev/null || restore_failed "restarting mox"
		fi
		say "The upgrade was undone, before anything was restarted: its files are as they were, and the"
		say "server runs what it ran ($(snapshot_versions "$SNAP"))."
		say "Files it replaced are in $REPLACED."
		return
	fi
	migrated=
	mail=
	PG=$(running postgres)
	schema=unknown
	[ -z "$PG" ] || schema=$(schema_version)
	if [ "$schema" = unknown ] || [ "$schema" != "$(cat "$SNAP/schema")" ]; then
		migrated=1
	fi
	if snapshot_has_mail "$SNAP"; then
		new_mox=$("$ENGINE" image inspect --format '{{.Id}}' "$(env_value MOX_IMAGE)" 2>/dev/null || echo unknown)
		[ "$new_mox" = "$(snapshot_image "$SNAP" MOX_IMAGE 3)" ] || mail=1
	fi

	stop_install || restore_failed "stopping the install"
	put_back_files "$SNAP" "${migrated:+keys}" || restore_failed "putting the install's files back"
	put_back_images "$SNAP" || restore_failed "putting the images back"
	if snapshot_has_mail "$SNAP"; then
		put_back_mox_config "$SNAP" || restore_failed "putting mox's configuration back"
	fi
	if [ -n "$mail" ]; then put_back_mail "$SNAP" || restore_failed "putting mox's data back"; fi
	if [ -n "$migrated" ]; then put_back_database "$SNAP" || restore_failed "putting the database back"; fi
	start_install || restore_failed "starting the previous versions (they did not answer within two minutes)"
	say "The upgrade was undone: the server runs what it ran before ($(snapshot_versions "$SNAP")),"
	say "with its files${migrated:+, database}${mail:+, mail data} as they were at ${SNAP##*/}."
	say "What it replaced is in $REPLACED."
	if [ -n "$migrated" ]; then
		say "The database put back because the upgrade had changed it; the changed one is kept as $ASIDE_DB."
	fi
	if [ -n "$mail" ]; then
		say "mox's data put back because the new mox had run on it; mail that came in meanwhile is only in"
		say "$REPLACED/mox/data."
	fi
}
on_exit() {
	status=$?
	if [ -z "$ARMED" ] || [ "$status" -eq 0 ]; then return 0; fi
	ARMED=
	trap - EXIT
	set +e
	undo_upgrade "$status"
	exit 1
}

# install.sh --rollback: the last snapshot back, everything in it.
rollback() {
	[ -f "$DIR/.env" ] || die "no install in $DIR; pass --dir"
	SNAP=$(snapshots | tail -n 1)
	[ -n "$SNAP" ] || die "no snapshot in $BACKUPS; an upgrade makes one before it changes anything"
	say "Snapshot:  $SNAP"
	say "Then:      $(snapshot_versions "$SNAP")"
	mox_now=$(env_value MOX_IMAGE)
	say "Now:       webmail $(env_value WEBMAIL_IMAGE)${mox_now:+, mox $mox_now}"
	if snapshot_has_mail "$SNAP"; then
		say "It puts back the image versions, settings and files, the webmail's database and mox's mail data as"
		say "they were then. Mail that came in and changes made since are not in the server it puts back; what it"
		say "replaces is kept beside it."
	else
		say "It puts back the image versions, settings and files and the webmail's database as they were then."
		say "Changes made since are not in what it puts back; what it replaces is kept beside it."
	fi
	# Room for the database again and mox's files except the messages, which are linked: an estimate.
	set -- "$SNAP/files"
	if snapshot_has_mail "$SNAP"; then set -- "$@" "$SNAP/mox/data"; fi
	need=$(($(copied_kb "$@") + 4 * $(du -k "$SNAP/webmail.dump" | cut -f 1) + 262144))
	free=$(free_kb "$BACKUPS")
	[ "$free" -ge "$need" ] ||
		die "not enough free disk space to put the snapshot back: about $((need / 1024)) MB needed, $((free / 1024)) MB free. Nothing was changed"
	if [ -z "$ASSUME_YES" ]; then
		[ -t 0 ] || die "--rollback asks before it changes anything; pass --yes to go ahead without asking"
		printf 'Type yes to go back to it: ' >&2
		read -r answer
		[ "$answer" = yes ] || die "nothing was changed"
	fi
	step "Rolling back to ${SNAP##*/}"
	umask 077
	REPLACED=$BACKUPS/replaced-$(now_stamp)
	stop_install || restore_failed "stopping the install"
	put_back_files "$SNAP" keys || restore_failed "putting the install's files back"
	put_back_images "$SNAP" || restore_failed "putting the images back"
	if snapshot_has_mail "$SNAP"; then
		put_back_mox_config "$SNAP" || restore_failed "putting mox's configuration back"
		put_back_mail "$SNAP" || restore_failed "putting mox's data back"
	fi
	put_back_database "$SNAP" || restore_failed "putting the database back"
	start_install || restore_failed "starting the versions put back (they did not answer within two minutes)"
	step "Rolled back"
	say "The server runs $(snapshot_versions "$SNAP") again,"
	if snapshot_has_mail "$SNAP"; then
		say "with the settings and files, the database and mox's mail data of ${SNAP##*/}."
		say "Mail apps fetch their mailboxes anew."
	else
		say "with the settings and files and the database of ${SNAP##*/}."
	fi
	say "What it replaced is kept: files in $REPLACED,"
	say "the database as $ASIDE_DB. Remove them when you no longer need them:"
	say "  rm -r $REPLACED"
	say "  $ENGINE compose -f $DIR/compose.yaml --env-file $DIR/.env exec postgres dropdb -U $user $ASIDE_DB"
}

if [ -n "$ROLLBACK" ]; then
	if [ -n "$DOMAIN$MAIL_HOST$ADMIN$ADMIN_HOSTS$NEW_SITES$IPS$PUBLIC_IP$DNS_PROVIDER$WEBMAIL_ONLY$WEBMAIL_HOST$OWN_PROXY$ADD_PART$REMOVE_PART" ]; then
		die "--rollback takes only --dir and --yes"
	fi
	rollback
	exit 0
fi

# An install without a mail server has a webmail host in .env where others have a mail host.
if [ -n "$(env_value EIGENPOST_WEBMAIL_HOST)" ]; then
	WEBMAIL_ONLY=1
elif [ -n "$WEBMAIL_ONLY" ] && [ -f "$DIR/.env" ]; then
	die "the install in $DIR has a mail server; --webmail-only is for a new install"
fi
if [ -z "$WEBMAIL_ONLY" ]; then
	[ -z "$WEBMAIL_HOST$OWN_PROXY" ] || die "--webmail-host and --own-proxy go with --webmail-only"
elif [ -n "$DOMAIN$MAIL_HOST$ADMIN$NEW_SITES$DNS_PROVIDER" ]; then
	die "--domain, --mail-host, --admin, --forward, --redirect and --dns are for an install with a mail server, not with --webmail-only"
fi

# The admin app is the one part that comes and goes; without it the install still runs its one-off tools.
NO_ADMIN=
if grep -q '^COMPOSE_PROFILES=' "$DIR/.env" 2>/dev/null && ! has_profile admin; then NO_ADMIN=1; fi
if [ -n "$ADD_PART$REMOVE_PART" ]; then
	case $ADD_PART:$REMOVE_PART in
	admin: | :admin) ;;
	*) die "--add and --remove take admin, one of them at a time" ;;
	esac
	[ -f "$DIR/.env" ] || die "no install in $DIR; pass --dir"
	[ -z "$ADD_PART" ] || NO_ADMIN=
	if [ -n "$REMOVE_PART" ] && [ -z "$NO_ADMIN" ]; then
		# Setup's one-time code is there until it is finished; before 1.0 it was beside the keys.
		if [ -e "$DIR/admin-keys/setup-code" ] || [ -e "$DIR/keys/setup-code" ]; then
			die "setup isn't finished: open its link first, or run install.sh again to see it. Nothing was changed"
		fi
		NO_ADMIN=1
	fi
fi

# The administrator is named only by --admin, on a new install; a re-run reads the one named then.
if [ -n "$ADMIN" ] && [ -f "$DIR/.env" ] && [ -z "$(env_value EIGENPOST_BOOTSTRAP_ADMIN_EMAIL)" ]; then
	die "--admin names the administrator of a new install; add administrators in the admin app"
fi

# The value of field $1 in the install's dns block, without quotes.
dns_value() {
	[ -f "$DIR/config/eigenpost.yaml" ] || return 0
	sed -n "/^dns:\$/,/^[^ ]/ s/^  $1: \"\{0,1\}\([^\"]*\)\"\{0,1\}\$/\1/p" "$DIR/config/eigenpost.yaml"
}

# --dns needs its settings and token before anything changes: from the environment, or kept from an
# earlier run with the same provider. DNS_YAML is the operator file's dns block for them.
if [ -n "$DNS_PROVIDER" ]; then
	# Each field as "yamlName:ENVIRONMENT_NAME", ? after an optional one.
	case $DNS_PROVIDER in
	cloudflare | hetzner | digitalocean | desec) dns_fields= ;;
	route53) dns_fields="accessKeyId:ACCESS_KEY_ID region:REGION?" ;;
	rfc2136) dns_fields="server:SERVER keyName:KEY_NAME keyAlgorithm:KEY_ALGORITHM?" ;;
	*) die "--dns takes cloudflare, hetzner, route53, digitalocean, desec or rfc2136" ;;
	esac
	same_provider=
	[ "$(dns_value provider)" != "$DNS_PROVIDER" ] || same_provider=1
	DNS_YAML="dns:
  provider: $DNS_PROVIDER"
	for field in $dns_fields; do
		key=${field%%:*}
		var=${field#*:}
		var=EIGENPOST_DNS_${var%\?}
		value=$(printenv "$var" || :)
		[ -n "$value" ] || [ -z "$same_provider" ] || value=$(dns_value "$key")
		if [ -z "$value" ]; then
			case $field in *\?) continue ;; esac
			die "--dns $DNS_PROVIDER needs $var"
		fi
		case $value in
		*[!][A-Za-z0-9._:-]*) die "$var holds characters no $key has" ;;
		esac
		DNS_YAML="$DNS_YAML
  $key: \"$value\""
	done
	[ -n "$DNS_TOKEN" ] || DNS_TOKEN=$(env_value EIGENPOST_DNS_TOKEN)
	[ -n "$DNS_TOKEN" ] || die "--dns $DNS_PROVIDER needs the provider's secret in EIGENPOST_DNS_TOKEN"
	# Base64 for a TSIG key or an AWS secret; nothing .env or compose would read differently.
	case $DNS_TOKEN in
	*[!A-Za-z0-9._+/=-]*) die "EIGENPOST_DNS_TOKEN holds characters no API token or key has" ;;
	esac
fi

[ -n "$DOMAIN" ] || DOMAIN=$(env_value EIGENPOST_DOMAIN)
[ -n "$MAIL_HOST" ] || MAIL_HOST=$(env_value EIGENPOST_MAIL_HOST)
[ -n "$ADMIN" ] || ADMIN=$(env_value EIGENPOST_BOOTSTRAP_ADMIN_EMAIL)
[ -n "$IPS" ] || IPS=$(env_value EIGENPOST_IPS)
[ -n "$PUBLIC_IP" ] || PUBLIC_IP=$(env_value EIGENPOST_PUBLIC_IP)

ask() {
	# $1 the question, $2 a default; the answer is printed.
	if [ -n "$ASSUME_YES" ] || ! [ -t 0 ]; then
		[ -n "$2" ] || die "missing answer: $1 (pass it as a flag)"
		printf '%s' "$2"
		return
	fi
	if [ -n "$2" ]; then
		printf '%s [%s]: ' "$1" "$2" >&2
	else
		printf '%s: ' "$1" >&2
	fi
	read -r answer
	printf '%s' "${answer:-$2}"
}

if [ -n "$WEBMAIL_ONLY" ]; then
	[ -n "$WEBMAIL_HOST" ] || WEBMAIL_HOST=$(env_value EIGENPOST_WEBMAIL_HOST)
	[ -n "$WEBMAIL_HOST" ] || WEBMAIL_HOST=$(ask "Webmail host name (webmail.example.com)" "")
	# Only for the admin app's suggested name.
	DOMAIN=${WEBMAIL_HOST#*.}
else
	[ -n "$DOMAIN" ] || DOMAIN=$(ask "Mail domain (example.com)" "")
	[ -n "$MAIL_HOST" ] || MAIL_HOST=$(ask "Mail server host name" "mail.$DOMAIN")
	# The webmail answers on the mail host.
	WEBMAIL_HOST=$MAIL_HOST
fi
DOMAINS_CONF=$DIR/mox/config/domains.conf
# The admin app's hosts mox serves, those set in the admin app among them. The admin app finds their
# handlers by the name eigenpost-admin-<host>.
CONF_ADMIN_HOSTS=
if [ -f "$DOMAINS_CONF" ]; then
	CONF_ADMIN_HOSTS=$(sed -n 's/^[[:space:]]*LogName: eigenpost-admin-//p' "$DOMAINS_CONF" | tr '\n' ' ')
fi
# The admin app's hosts given to the install: those of earlier runs, then any new ones. The admin app
# answers nowhere else, so there is always one.
KEPT_ADMIN_HOSTS=$(env_value EIGENPOST_ADMIN_HOSTS | tr ',' ' ')
if [ -z "$(printf '%s' "$ADMIN_HOSTS$KEPT_ADMIN_HOSTS$CONF_ADMIN_HOSTS" | tr -d ' ')" ]; then
	ADMIN_HOSTS=$(ask "Admin app host name" "admin.$DOMAIN")
fi

lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
DOMAIN=$(lower "$DOMAIN")
MAIL_HOST=$(lower "$MAIL_HOST")
WEBMAIL_HOST=$(lower "$WEBMAIL_HOST")
ADMIN=$(lower "$ADMIN")

valid_name() {
	case $1 in
	"" | *[!a-z0-9.-]* | .* | *. | *..* | *.-* | *-.* | -*) return 1 ;;
	*.*) return 0 ;;
	*) return 1 ;;
	esac
}
valid_name "$WEBMAIL_HOST" || die "not a host name: $WEBMAIL_HOST"
[ -n "$WEBMAIL_ONLY" ] || valid_name "$DOMAIN" || die "not a domain name: $DOMAIN"
merged=
for host in $KEPT_ADMIN_HOSTS $ADMIN_HOSTS; do
	host=$(lower "$host")
	valid_name "$host" || die "not a host name: $host"
	# An admin host there would hide the webmail.
	[ "$host" != "$WEBMAIL_HOST" ] || die "the admin app needs a host of its own, not $WEBMAIL_HOST"
	case " $merged " in
	*" $host "*) ;;
	*) merged="${merged:+$merged }$host" ;;
	esac
done
ADMIN_HOSTS=$merged
if [ -n "$ADMIN" ]; then
	case $ADMIN in
	*@"$DOMAIN") ;;
	*) die "the administrator's address must be in $DOMAIN: $ADMIN" ;;
	esac
	case ${ADMIN%@*} in
	"" | *[!a-z0-9._+-]*) die "not a mailbox address: $ADMIN" ;;
	esac
fi
POSTMASTER=postmaster@$DOMAIN

# --- Other web sites ------------------------------------------------------------------------------

# Web sites that were on this server before mox took ports 80 and 443, served by mox as a forward to
# their own web server or as a redirect. sites.conf keeps them across runs: one "forward|redirect host
# URL" per line.
SITES_FILE=$DIR/sites.conf

# Sets URL_BASE (scheme://host[:port]), URL_PATH (at least /) and URL_TARGET (the host alone) from
# the URL in $3, the $1 for host $2; dies when it isn't a plain http or https URL.
split_url() {
	case $3 in
	http://*) URL_BASE=http:// rest=${3#http://} ;;
	https://*) URL_BASE=https:// rest=${3#https://} ;;
	*) die "$1 $2: the URL must start with http:// or https://: $3" ;;
	esac
	case $rest in
	*[!A-Za-z0-9._~:/%-]*) die "$1 $2: only letters, digits and . _ ~ : / % - are allowed in the URL: $3" ;;
	esac
	authority=${rest%%/*}
	URL_PATH=${rest#"$authority"}
	URL_PATH=${URL_PATH:-/}
	URL_TARGET=$(lower "${authority%:*}")
	port=
	case $authority in
	*:*)
		port=${authority##*:}
		case $port in
		"" | *[!0-9]* | 0*) die "$1 $2: not a port in $3" ;;
		esac
		[ "$port" -le 65535 ] || die "$1 $2: not a port in $3"
		;;
	esac
	case $URL_TARGET in
	localhost) ;;
	*[!0-9.]*) valid_name "$URL_TARGET" || die "$1 $2: not a host name in $3" ;;
	*.*.*.*) ;;
	*) die "$1 $2: not an address in $3" ;;
	esac
	URL_BASE=$URL_BASE$URL_TARGET${port:+:$port}
}

# The mail host and the admin app's hosts are the webmail's, mox answers MTA-STS and autoconfig hosts
# itself, and the mail server's and the webmail's own ports on loopback stay private.
check_site() {
	kind=$1 host=$2 url=$3
	valid_name "$host" || die "$kind: not a host name: $host"
	[ "$host" != "$MAIL_HOST" ] || die "$kind: $host is the mail host, the webmail's; a site needs a host of its own"
	case " $ADMIN_HOSTS $CONF_ADMIN_HOSTS " in
	*" $host "*) die "$kind: $host is an admin host; a site needs a host of its own" ;;
	esac
	case $host in
	mta-sts.* | autoconfig.*) die "$kind: mox answers $host itself; a site needs another host" ;;
	esac
	split_url "$kind" "$host" "$url"
	case $kind in
	forward)
		case $URL_TARGET in
		127.0.0.1 | localhost)
			case $port in
			143 | 587 | 1080 | 4190 | 5432 | 8090 | 8091 | 8092) die "forward $host: port $port is the mail server's or Eigenpost's own" ;;
			esac
			;;
		esac
		;;
	redirect)
		[ "$URL_TARGET" != "$host" ] || die "redirect $host: it would redirect to itself"
		;;
	*) die "$SITES_FILE: unknown kind $kind; use forward or redirect" ;;
	esac
}

# The sites of earlier runs, then the flags': a host given again takes its new URL.
SITES=
add_site() {
	host=$(lower "$2")
	check_site "$1" "$host" "$3"
	url=$URL_BASE$URL_PATH
	kept=
	for site in $SITES; do
		rest=${site#*|}
		[ "${rest%%|*}" = "$host" ] || kept="$kept $site"
	done
	SITES="$kept $1|$host|$url"
}
if [ -f "$SITES_FILE" ]; then
	while read -r kind host url extra; do
		case $kind in "" | "#"*) continue ;; esac
		if [ -z "$url" ] || [ -n "$extra" ]; then
			die "$SITES_FILE: each line is: forward|redirect host URL"
		fi
		add_site "$kind" "$host" "$url"
	done <"$SITES_FILE"
fi
for site in $NEW_SITES; do
	kind=${site%%|*}
	rest=${site#*|}
	add_site "$kind" "${rest%%|*}" "${rest#*|}"
done
SITE_HOSTS=
for site in $SITES; do
	rest=${site#*|}
	SITE_HOSTS="$SITE_HOSTS ${rest%%|*}"
done

# The addresses mox listens on for the internet: the source address of the default routes. The
# documentation addresses below are never contacted; they only pick a route.
detect_ips() {
	for target in 192.0.2.1 2001:db8::1; do
		ip route get "$target" 2>/dev/null |
			sed -n 's/.* src \([0-9a-fA-F.:]*\).*/\1/p' | head -n 1
	done
}
[ -n "$IPS" ] || IPS=$(detect_ips | tr '\n' ' ')
IPS=$(printf '%s' "$IPS" | tr -s ' ' | sed 's/^ //; s/ $//')
[ -n "$IPS" ] || die "could not find this server's addresses; pass --ip"

is_private() {
	case $1 in
	10.* | 192.168.* | 172.1[6-9].* | 172.2[0-9].* | 172.3[01].* | 100.6[4-9].* | 100.[7-9][0-9].* | 100.1[01][0-9].* | 100.12[0-7].* | f[cd]*) return 0 ;;
	*) return 1 ;;
	esac
}

if [ -n "$WEBMAIL_ONLY" ]; then
	say "Webmail:        $WEBMAIL_HOST, without a mail server"
else
	say "Domain:         $DOMAIN"
	say "Mail host:      $MAIL_HOST"
fi
say "Administrator:  ${ADMIN:-set up in the browser}"
if [ -n "$NO_ADMIN" ]; then say "Admin app:      off"; else say "Admin app:      ${ADMIN_HOSTS:-$CONF_ADMIN_HOSTS}"; fi
if [ -n "$WEBMAIL_ONLY" ]; then
	# Kept from the first run unless given now; COMPOSE_PROFILES in .env names what runs.
	if [ -f "$DIR/.env" ] && ! has_profile proxy; then OWN_PROXY=1; fi
	https="this install's, on ports 80 and 443"
	[ -z "$OWN_PROXY" ] || https="your own web server's"
	say "HTTPS:          $https"
else
	say "Sites:          ${SITE_HOSTS:-none}"
fi
say "Addresses:      $IPS${PUBLIC_IP:+ (public $PUBLIC_IP)}"
say "Folder:         $DIR"
say "Engine:         $ENGINE"

# Until 1.0 one service, backend, was all three.
if [ -f "$DIR/compose.override.yaml" ] && grep -q '^  backend:' "$DIR/compose.override.yaml"; then
	die "$DIR/compose.override.yaml changes the service backend, which is now three: auth, webmail and admin. Give each what it needs there, then run this again. Nothing was changed"
fi

# Another web server on the ports stops the install here, before it changes anything.
listening() { cat /proc/net/tcp /proc/net/tcp6 2>/dev/null | awk '$4 == "0A" && $2 ~ /:(0050|01BB)$/ { f = 1 } END { exit !f }'; }
if [ -n "$WEBMAIL_ONLY" ] && [ -z "$OWN_PROXY" ] && [ -z "$(running proxy)" ] && listening; then
	die "a web server already uses port 80 or 443. Pass --own-proxy to put it in front of the webmail, or stop it. Nothing was changed"
fi

for image in "$AUTH_IMAGE" "$WEBMAIL_IMAGE" "$ADMIN_IMAGE" "$INSTALLER_IMAGE"; do
	[ -n "$image" ] ||
		die "this folder is not a release (it has no VERSION file): get one from https://github.com/eigenpost/eigenpost/releases, or name the images to run in EIGENPOST_AUTH_IMAGE and the others. Nothing was changed"
done

# An upgrade saves what it is about to change, and from then on a failure puts it back. A new install,
# or one that never finished starting, has nothing to go back to.
if [ -f "$DIR/.env" ]; then
	if { [ -n "$WEBMAIL_ONLY" ] || [ -f "$DIR/mox/config/mox.conf" ]; } && [ -n "$(ls -A "$DIR/postgres" 2>/dev/null)" ]; then
		snapshot
		ARMED=1
		trap on_exit EXIT
		# Interrupted, the upgrade is undone too.
		trap 'exit 130' INT TERM
	else
		say "No snapshot: the install in $DIR never finished, so there is nothing to go back to"
	fi
fi

# --- Files ----------------------------------------------------------------------------------------

umask 077
mkdir -p "$DIR/config" "$DIR/keys" "$DIR/admin-keys" "$DIR/auth-keys" "$DIR/postgres"
[ -n "$WEBMAIL_ONLY" ] || mkdir -p "$DIR/mox/config/dkim" "$DIR/mox/data"
# The sites file is written only when sites are given, so hand edits and comments stay otherwise.
if [ -n "$NEW_SITES" ]; then
	{
		say "# The web sites mox serves beside Eigenpost's, one \"forward|redirect host URL\" per line. Written by"
		say "# install.sh, which reads it on every run: edit it, then run install.sh again. Removing a line"
		say "# doesn't remove the site from mox; delete its site-<host> handler in mox/config/domains.conf too."
		for site in $SITES; do
			rest=${site#*|}
			say "${site%%|*} ${rest%%|*} ${rest#*|}"
		done
	} >"$SITES_FILE.tmp"
	mv "$SITES_FILE.tmp" "$SITES_FILE"
	say "sites.conf written"
fi
# The bundle's own file: replaced on every run, so an upgrade brings its changes. The operator's own
# changes go in compose.override.yaml beside it, which no run touches.
cp "$SRC/compose.yaml" "$DIR/compose.yaml"
chmod 644 "$DIR/compose.yaml"

rand_hex() { od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'; }

MOX_IMAGE=${EIGENPOST_MOX_IMAGE:-$MOX_IMAGE_PIN}
RESOLVER_IMAGE=${EIGENPOST_RESOLVER_IMAGE:-$RESOLVER_IMAGE_PIN}
PROXY_IMAGE=$PROXY_IMAGE_PIN
# The parts compose.yaml runs beside the services.
if [ -z "$WEBMAIL_ONLY" ]; then BASE=mail; elif [ -z "$OWN_PROXY" ]; then BASE=proxy; else BASE=; fi
# And the services that run Eigenpost's own code and read its operator file. Setup stands in for the admin app
# until it is finished, then ends at once on every start.
if [ -n "$NO_ADMIN" ]; then
	PROFILES=$BASE
	SERVICES="auth webmail"
else
	PROFILES=${BASE:+$BASE,}admin
	SERVICES="auth webmail setup admin"
fi

step "Settings"
if [ -f "$DIR/.env" ]; then
	say "$DIR/.env kept; image versions set to this bundle's"
	# Only the image lines change, and the admin hosts when one was added; everything else stays as
	# generated.
	sed -i \
		-e "s|^MOX_IMAGE=.*|MOX_IMAGE=$MOX_IMAGE|" \
		-e "s|^AUTH_IMAGE=.*|AUTH_IMAGE=$AUTH_IMAGE|" \
		-e "s|^WEBMAIL_IMAGE=.*|WEBMAIL_IMAGE=$WEBMAIL_IMAGE|" \
		-e "s|^ADMIN_IMAGE=.*|ADMIN_IMAGE=$ADMIN_IMAGE|" \
		-e "s|^INSTALLER_IMAGE=.*|INSTALLER_IMAGE=$INSTALLER_IMAGE|" \
		-e "s|^POSTGRES_IMAGE=.*|POSTGRES_IMAGE=$POSTGRES_IMAGE_PIN|" \
		-e "s|^RESOLVER_IMAGE=.*|RESOLVER_IMAGE=$RESOLVER_IMAGE|" \
		-e "s|^PROXY_IMAGE=.*|PROXY_IMAGE=$PROXY_IMAGE|" \
		-e "s|^EIGENPOST_ADMIN_HOSTS=.*|EIGENPOST_ADMIN_HOSTS=$(printf '%s' "$ADMIN_HOSTS" | tr ' ' ',')|" \
		"$DIR/.env"
	# Installs from before the resolver have no line for it.
	[ -n "$WEBMAIL_ONLY" ] || grep -q '^RESOLVER_IMAGE=' "$DIR/.env" || sed -i "/^POSTGRES_IMAGE=/a RESOLVER_IMAGE=$RESOLVER_IMAGE" "$DIR/.env"
	# Those from before 1.0 have one image for everything.
	grep -q '^AUTH_IMAGE=' "$DIR/.env" ||
		sed -i "/^WEBMAIL_IMAGE=/a AUTH_IMAGE=$AUTH_IMAGE\nADMIN_IMAGE=$ADMIN_IMAGE\nINSTALLER_IMAGE=$INSTALLER_IMAGE" "$DIR/.env"
	grep -q '^EIGENPOST_ADMIN_HOSTS=' "$DIR/.env" ||
		printf 'EIGENPOST_ADMIN_HOSTS=%s\n' "$(printf '%s' "$ADMIN_HOSTS" | tr ' ' ',')" >>"$DIR/.env"
else
	db_password=$(rand_hex 24)
	master_key=$(dd if=/dev/urandom bs=32 count=1 2>/dev/null | base64 | tr -d '\n')
	if [ -n "$WEBMAIL_ONLY" ]; then
		part_lines="PROXY_IMAGE=$PROXY_IMAGE

EIGENPOST_WEBMAIL_HOST=$WEBMAIL_HOST"
	else
		part_lines="MOX_IMAGE=$MOX_IMAGE
RESOLVER_IMAGE=$RESOLVER_IMAGE

EIGENPOST_DOMAIN=$DOMAIN
EIGENPOST_MAIL_HOST=$MAIL_HOST"
	fi
	cat >"$DIR/.env" <<EOF
# Written once by install.sh. Back it up with the rest of this folder; the master key and keys/ are
# needed to read the stored passwords. Re-running install.sh changes only the image lines.
AUTH_IMAGE=$AUTH_IMAGE
WEBMAIL_IMAGE=$WEBMAIL_IMAGE
ADMIN_IMAGE=$ADMIN_IMAGE
INSTALLER_IMAGE=$INSTALLER_IMAGE
POSTGRES_IMAGE=$POSTGRES_IMAGE_PIN
$part_lines
EIGENPOST_ADMIN_HOSTS=$(printf '%s' "$ADMIN_HOSTS" | tr ' ' ',')
EIGENPOST_IPS=$IPS
EIGENPOST_PUBLIC_IP=$PUBLIC_IP

POSTGRES_USER=eigenpost
POSTGRES_DB=eigenpost
POSTGRES_PASSWORD=$db_password
EIGENPOST_DATABASE_URL=postgres://eigenpost:$db_password@127.0.0.1:5432/eigenpost?sslmode=disable
EIGENPOST_MASTER_KEY=$master_key
EOF
	# Naming the administrator outright skips the browser setup.
	if [ -n "$ADMIN" ]; then
		printf '\n# The first administrator, named by --admin; the browser setup is skipped.\nEIGENPOST_BOOTSTRAP_ADMIN_EMAIL=%s\n' "$ADMIN" >>"$DIR/.env"
	fi
	say "$DIR/.env written"
fi
if ! grep -qx "COMPOSE_PROFILES=$PROFILES" "$DIR/.env"; then
	set_env_value COMPOSE_PROFILES "$PROFILES" "The parts that run beside auth and the webmail: mail (mox and its resolver) or proxy (HTTPS without mox), and admin."
fi
# migrate makes each service's database user, with these passwords.
for service in AUTH WEBMAIL ADMIN; do
	[ -n "$(env_value "${service}_DB_PASSWORD")" ] ||
		set_env_value "${service}_DB_PASSWORD" "$(rand_hex 24)" "The password of one service's own user of the database."
done
if [ -n "$DNS_PROVIDER" ] && [ "$(env_value EIGENPOST_DNS_TOKEN)" != "$DNS_TOKEN" ]; then
	set_env_value EIGENPOST_DNS_TOKEN "$DNS_TOKEN" "The DNS provider's API token (--dns); eigenpost.yaml's dns names the provider."
	say "$DIR/.env: DNS provider's token set"
fi

# The install's database and its user, as .env names them.
DB_USER=$(env_value POSTGRES_USER)
DB_USER=${DB_USER:-eigenpost}
DB_NAME=$(env_value POSTGRES_DB)
DB_NAME=${DB_NAME:-$DB_USER}
database_up() {
	compose up -d postgres >/dev/null 2>&1 || return 1
	tries=0
	until compose exec -T postgres pg_isready -h 127.0.0.1 -U "$DB_USER" -d "$DB_NAME" >/dev/null 2>&1; do
		tries=$((tries + 1))
		[ "$tries" -lt 60 ] || return 1
		sleep 2
	done
}

step "Images"
for key in $IMAGE_KEYS; do
	image=$(env_value "$key")
	case $key:$BASE in
	MOX_IMAGE:mail | RESOLVER_IMAGE:mail | PROXY_IMAGE:proxy) ;;
	MOX_IMAGE:* | RESOLVER_IMAGE:* | PROXY_IMAGE:*) continue ;;
	INSTALLER_IMAGE:*) [ -z "$NO_ADMIN" ] || continue ;;
	esac
	if "$ENGINE" image inspect "$image" >/dev/null 2>&1; then
		say "$image present"
	else
		"$ENGINE" pull "$image"
	fi
done

# The mail server: its resolver, checks and configuration.
if [ -z "$WEBMAIL_ONLY" ]; then
	# shellcheck source=mail/configure.sh
	. "$SRC/mail/configure.sh"
fi
# The services run as user 65532; each gets only the folders compose.yaml gives it.
chown 65532:65532 "$DIR/config" "$DIR/keys" "$DIR/admin-keys" "$DIR/auth-keys"

# --- The services' settings -----------------------------------------------------------------------

step "Eigenpost"
# The operator file's settings for this install's own mail server and web.
install_yaml() {
	cat <<EOF
# Written once by install.sh. Every key: docs/hosting/configuration.md in the webmail repository.
# Edits apply when the services restart: docker compose restart auth webmail admin

# The address people open, for the links Eigenpost mails.
webmail: "https://$WEBMAIL_HOST"

# The web server in front forwards the requests from loopback and passes the client's address along.
trustProxy: ["127.0.0.1/32"]
EOF
	if [ -z "$WEBMAIL_ONLY" ]; then
		cat <<EOF

# mox, on this machine's loopback interface. The containers map the mail host's name to
# 127.0.0.1, since mox answers its admin interface only to its own name, localhost or an address.
bundled:
  imap:  {host: "$MAIL_HOST", port: 143, tls: "none"}
  smtp:  {host: "$MAIL_HOST", port: 587, tls: "none"}
  sieve: {host: "$MAIL_HOST", port: 4190, tls: "none"}
  admin: "http://$MAIL_HOST:1080/admin/"
  adminPasswordFile: /etc/eigenpost-admin-keys/mox-admin-password
EOF
	fi
	if [ -n "$ADMIN_HOSTS" ]; then
		cat <<EOF

# The admin app's addresses: the dashboard, for administrators only. Any host names, on any domain.
# Once they are changed in the admin app, its list wins.
admin:
  hosts: [$hosts_yaml]
EOF
	fi
}

hosts_yaml=$(for host in $ADMIN_HOSTS; do printf '"%s", ' "$host"; done | sed 's/, $//')
config_changed=
if [ -f "$DIR/config/eigenpost.yaml" ]; then
	say "eigenpost.yaml kept"
	if grep -qxE '  adminPasswordFile: "?mox-admin-password"?' "$DIR/config/eigenpost.yaml"; then
		sed -i 's|^  adminPasswordFile: .*|  adminPasswordFile: /etc/eigenpost-admin-keys/mox-admin-password|' "$DIR/config/eigenpost.yaml"
		say "eigenpost.yaml: mox's administrator password is read from admin-keys/"
	fi
	# A host added on this run goes into the admin app's list.
	if [ -n "$ADMIN_HOSTS" ] && ! grep -qxF "  hosts: [$hosts_yaml]" "$DIR/config/eigenpost.yaml"; then
		if grep -q '^admin:$' "$DIR/config/eigenpost.yaml"; then
			sed -i "/^admin:\$/,/^[^ ]/ s|^  hosts: .*|  hosts: [$hosts_yaml]|" "$DIR/config/eigenpost.yaml"
		else
			printf '\nadmin:\n  hosts: [%s]\n' "$hosts_yaml" >>"$DIR/config/eigenpost.yaml"
		fi
		grep -qxF "  hosts: [$hosts_yaml]" "$DIR/config/eigenpost.yaml" ||
			die "could not set admin.hosts in $DIR/config/eigenpost.yaml; set it to [$hosts_yaml] by hand"
		config_changed=1
		say "eigenpost.yaml: admin hosts now $ADMIN_HOSTS"
	fi
else
	install_yaml >"$DIR/config/eigenpost.yaml"
	chown 65532:65532 "$DIR/config/eigenpost.yaml"
	chmod 400 "$DIR/config/eigenpost.yaml"
	say "eigenpost.yaml written"
fi
# --dns: the provider, and where certificates proved through DNS come from. A re-run without the flag
# keeps both; given again, it sets the provider and its settings as given.
if [ -n "$DNS_PROVIDER" ]; then
	yaml=$DIR/config/eigenpost.yaml
	# The dns block in place of the one there, else at the end.
	if grep -q '^dns:' "$yaml"; then
		DNS_YAML=$DNS_YAML awk '/^dns:/ { print ENVIRON["DNS_YAML"]; skip = 1; next }
			skip && /^  / { next }
			{ skip = 0; print }' "$yaml" >"$yaml.new"
	else
		{
			cat "$yaml"
			printf '\n# The DNS provider the records are published through; its secret is in .env.\n%s\n' "$DNS_YAML"
		} >"$yaml.new"
	fi
	if cmp -s "$yaml" "$yaml.new"; then
		rm "$yaml.new"
	else
		mv "$yaml.new" "$yaml"
		config_changed=1
	fi
	if ! sed -n '/^bundled:$/,/^[^ ]/p' "$yaml" | grep -q '^  acmeDirectory:'; then
		sed -i "/^bundled:\$/,/^[^ ]/ s|^\(  adminPasswordFile: .*\)\$|\1\n  acmeDirectory: \"$ACME_DIRECTORY\"|" "$yaml"
		config_changed=1
	fi
	grep -q '^  acmeDirectory:' "$yaml" || die "could not set bundled.acmeDirectory in $yaml"
	chown 65532:65532 "$yaml"
	chmod 400 "$yaml"
	say "eigenpost.yaml: DNS records published through $DNS_PROVIDER"
fi
# The extra certificate authorities a test gives mox, for the services too: their DNS provider and ACME
# directory are then the test's.
if [ -n "$EXTRA_CA" ] && ! [ -f "$DIR/config/extra-ca.pem" ]; then
	cp "$EXTRA_CA" "$DIR/config/extra-ca.pem"
	chown 65532:65532 "$DIR/config/extra-ca.pem"
fi
if [ -f "$DIR/config/extra-ca.pem" ] && [ -z "$(env_value EIGENPOST_WEBMAIL_CA)" ]; then
	set_env_value EIGENPOST_WEBMAIL_CA /etc/eigenpost/extra-ca.pem "Extra certificate authorities the services trust beside the system's."
fi

# --- HTTPS without mox ----------------------------------------------------------------------------

# Without mox, Caddy gets the certificates and passes each host on to its app. The file is this bundle's,
# written on every run.
proxy_changed=
if [ "$BASE" = proxy ]; then
	mkdir -p "$DIR/caddy"
	if [ -n "$EXTRA_CA" ]; then cp "$EXTRA_CA" "$DIR/caddy/extra-ca.pem"; fi
	{
		say "# Written by install.sh on every run; the HTTPS in front of the webmail and the admin app."
		say "{"
		say "${T}admin off"
		[ -z "${EIGENPOST_ACME_DIRECTORY:-}" ] || say "${T}acme_ca $ACME_DIRECTORY"
		[ ! -f "$DIR/caddy/extra-ca.pem" ] || say "${T}acme_ca_root /data/extra-ca.pem"
		say "}"
		say "(app) {"
		say "${T}encode zstd gzip"
		say "${T}header Strict-Transport-Security \"max-age=31536000\""
		say "${T}reverse_proxy 127.0.0.1:{args[0]}"
		say "}"
		say "$WEBMAIL_HOST {"
		say "${T}import app 8090"
		say "}"
		for host in $([ -n "$NO_ADMIN" ] || say "$ADMIN_HOSTS"); do
			say "$host {"
			say "${T}import app 8091"
			say "}"
		done
	} >"$DIR/Caddyfile.new"
	if cmp -s "$DIR/Caddyfile.new" "$DIR/Caddyfile"; then
		rm "$DIR/Caddyfile.new"
	else
		[ ! -f "$DIR/Caddyfile" ] || proxy_changed=1
		mv "$DIR/Caddyfile.new" "$DIR/Caddyfile"
		say "Caddyfile written"
	fi
fi

# --- Start ----------------------------------------------------------------------------------------

step "Start"
if ! [ -f "$DIR/keys/keyset.json" ]; then
	compose run --rm --no-deps -T keys init --out /etc/eigenpost-keys/keyset.json </dev/null >/dev/null
	say "keys/keyset.json written"
fi
# From here the new versions may run, and change the database and mox's data.
STARTED=1
# Compose leaves the containers of a part that is now off: a proxy --own-proxy replaces, or the admin app.
[ -z "$OWN_PROXY$NO_ADMIN" ] || remove_unnamed_services
compose up -d --remove-orphans

# $1 what is awaited, then the command that succeeds once it is there. Two minutes at most, or
# EIGENPOST_START_TIMEOUT seconds: a try every two seconds.
await() {
	what=$1
	shift
	tries=0
	until "$@" >/dev/null 2>&1; do
		tries=$((tries + 1))
		[ "$tries" -lt $((START_TIMEOUT / 2)) ] || die "$what did not start; see: $ENGINE compose -f $DIR/compose.yaml logs"
		sleep 2
	done
}
[ -n "$WEBMAIL_ONLY" ] || await "mox" compose exec -T mox mox config account list
await_services() {
	await "auth" here http://127.0.0.1:8092/healthz
	await "the webmail" here http://127.0.0.1:8090/healthz
	[ -n "$NO_ADMIN" ] || await "the admin app" here http://127.0.0.1:8091/healthz
}
await_services

if [ -z "$WEBMAIL_ONLY" ]; then
	# shellcheck source=mail/sign-in.sh
	. "$SRC/mail/sign-in.sh"
fi
# The services read the operator file at start.
if [ -n "$config_changed" ]; then
	# shellcheck disable=SC2086 # a list of services
	compose restart $SERVICES >/dev/null
	await_services
fi
# Caddy reads its file at start.
[ -z "$proxy_changed" ] || compose restart proxy >/dev/null
say "Running: ${MAIL_HOST:+mox }auth webmail$([ -n "$NO_ADMIN" ] || echo " admin")"

# The first mailbox's password, for an administrator named outright: set once, shown once, never
# stored here.
first_password=
if [ -n "$ADMIN" ] && ! [ -f "$DIR/.first-mailbox" ]; then
	first_password=$(rand_hex 12)
	printf '%s\n' "$first_password" | compose exec -T mox mox setaccountpassword "$ADMIN" >/dev/null
	date -u >"$DIR/.first-mailbox"
	say "Password set for $ADMIN"
fi

# While the browser setup is still to do, its one-time code is in the admin app's folder: setup writes a new
# one at every start, before it answers, and removes it once it is finished. Something answered at the admin
# app's address above, so a code there now is the running setup's.
setup_code=
[ ! -s "$DIR/admin-keys/setup-code" ] || setup_code=$(tr -d '[:space:]' <"$DIR/admin-keys/setup-code")

# The admin app's hosts as mox serves them: the install's, and those set in the admin app since, by
# their handlers' stored name.
if [ -n "$WEBMAIL_ONLY" ]; then
	WEB_ADMIN_HOSTS=$ADMIN_HOSTS
else
	WEB_ADMIN_HOSTS=$(sed -n 's/^[[:space:]]*LogName: eigenpost-admin-//p' "$MOXCONF/domains.conf" | tr '\n' ' ')
fi
[ -z "$NO_ADMIN" ] || WEB_ADMIN_HOSTS=
# The address records of the hosts in list $1, as a zone file has them.
address_records() {
	for host in $1; do
		for ip in ${PUBLIC_IP:-${DNS_IPS:-$IPS}}; do
			case $ip in
			*:*) say "$host.                    AAAA $ip" ;;
			*) say "$host.                    A $ip" ;;
			esac
		done
	done
}

# --- What to do next ------------------------------------------------------------------------------

if [ -z "$WEBMAIL_ONLY" ]; then
	# shellcheck source=mail/records.sh
	. "$SRC/mail/records.sh"
else
	step "DNS records"
	say "Set these at your DNS provider."
	say ""
	say "BEGIN DNS RECORDS"
	address_records "$WEBMAIL_HOST $WEB_ADMIN_HOSTS"
	say "END DNS RECORDS"
	if [ -n "$OWN_PROXY" ]; then
		step "Your web server"
		say "Give both hosts HTTPS and pass them on with their own Host header and the client's address in"
		say "X-Forwarded-For:"
		say "  https://$WEBMAIL_HOST to http://127.0.0.1:8090"
		for host in $WEB_ADMIN_HOSTS; do say "  https://$host to http://127.0.0.1:8091"; done
	fi
fi

step "Done"
# The upgrade went through; a later failure here would only be in what is printed.
ARMED=
remove_old_images
say "Webmail:        https://$WEBMAIL_HOST (once the records are set)"
for host in $WEB_ADMIN_HOSTS; do say "Admin app:      https://$host"; done
for site in $SITES; do
	rest=${site#*|}
	say "Site:           https://${rest%%|*} (${site%%|*} to ${rest#*|})"
done
if [ -n "$setup_code" ]; then
	say "Set up:         https://${WEB_ADMIN_HOSTS%% *}/setup?code=$setup_code"
	say "Open it once the records are set. The link is for one setup: it stops working when setup is"
	say "finished, and a restart replaces its code (run install.sh again to see the new one)."
elif [ -n "$ADMIN" ]; then
	say "Administrator:  $ADMIN"
	if [ -n "$first_password" ]; then
		say "Password:       $first_password"
		say "This password is shown only now. Sign in and change it in Settings."
	else
		say "Password:       unchanged"
	fi
elif [ -z "$NO_ADMIN" ]; then
	say "Setup is finished. Administrators sign in to the admin app with their mailbox address."
fi
if [ -n "$NO_ADMIN" ]; then
	say "Admin app:      off; to bring it back: sh install.sh --add admin. Until then nothing checks for new"
	say "                versions, renews certificates proved through DNS or clears old records."
fi
if [ -n "$SNAP" ]; then
	say "Snapshot:       $SNAP, from before this upgrade; to go back to it: sh install.sh --rollback"
fi
