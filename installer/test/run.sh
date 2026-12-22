#!/bin/sh
# Proves the install end to end on a simulated internet (test/compose.yaml): three fresh servers install
# from nothing, the server under test's zone files are imported into the DNS while the other server
# publishes its own through a fake Cloudflare (--dns cloudflare), Pebble issues the certificates, the
# server under test is set up through its printed setup link as a browser would (the mail server, the first
# administrator, who it is for), the administrator adds an admin host and a mailbox through the admin app's
# API, mail goes out and comes back signed, filters, the auto-reply and forwarding set through the
# webmail act on mail from outside, web sites that were on the server before keep working through mox (a
# forward to a service on the server's loopback and redirects), and a second run of the install upgrades
# without losing anything, or undoes itself when it fails, and --rollback goes back. The other server
# installs unattended, with --admin, and its re-run adds an admin host and sites, keeping its person
# signed in; its administrator orders a wildcard certificate, proved through the DNS provider, which mox
# serves. A third server gets the webmail alone (--webmail-only), for a mailbox on the other server, as an
# operator does it: the one-line install, then the eigenpost command and its service for everything after
# (test/front.sh). The first two run the engine script itself. Everything is torn down at the end; KEEP=1 keeps it. The end lists every PASS and what each
# phase took.
#
# The servers install the bundle a release publishes (scripts/bundle.sh), as version $SIM_VERSION.
#
# Needs Docker with the compose plugin and Eigenpost's images in $AUTH_IMAGE, $WEBMAIL_IMAGE, $ADMIN_IMAGE and
# $INSTALLER_IMAGE (default eigenpost-auth:dev and so on; `make images` builds them). Eigenpost's mox is the
# published one images/Dockerfile pins, unless $MOX_IMAGE names another. Internet is needed only to pull
# missing images, and to build the test client (test/client) the first time.
#
# With PREVIOUS set to the folder of an earlier release's bundle, the outside server is first installed with
# that one, its own images included, and its re-run is the upgrade to this version: taken back with
# --rollback, then done again.
#
# The simulated internet is the /24 network SIM_NET names by its first three octets (default 203.0.113,
# a documentation range, so no address in it belongs to anyone), in the compose project SIM_PROJECT
# (default eigenpost-sim), with its files in test/work/<project>. Two runs go side by side with a
# different SIM_NET and SIM_PROJECT each; SIM_NET must not overlap a Docker network already on the host.

set -eu

TEST=$(cd "$(dirname "$0")" && pwd)
ROOT=$(dirname "$TEST")
SIM_NET=${SIM_NET:-203.0.113}
SIM_PROJECT=${SIM_PROJECT:-eigenpost-sim}
printf '%s' "$SIM_NET" | grep -Eqx '([0-9]{1,3}\.){2}[0-9]{1,3}' || {
	echo "SIM_NET must be a network's first three octets, such as 203.0.113" >&2
	exit 2
}
printf '%s' "$SIM_PROJECT" | grep -Eqx '[a-z0-9][a-z0-9_-]*' || {
	echo "SIM_PROJECT must be a compose project name: lowercase letters, digits, - and _" >&2
	exit 2
}
# The zone that holds the network's reverse DNS: its octets backwards.
REVERSE_ZONE=$(printf '%s' "$SIM_NET" | awk -F. '{ print $3 "." $2 "." $1 ".in-addr.arpa" }')
WORK=$TEST/work/$SIM_PROJECT
# test/compose.yaml reads both.
SIM_WORK=$WORK
# The token the fake Cloudflare takes, and the outside server's install is given.
SIM_DNS_TOKEN=sim-dns-$(date +%s)
PREVIOUS=${PREVIOUS:+$(cd "$PREVIOUS" && pwd)}
export SIM_NET SIM_WORK SIM_DNS_TOKEN PREVIOUS
# The image the engine pins under the name $1.
pin() { sed -n "s/^FROM \([^ ]*\) AS $1\$/\1/p" "$ROOT/images/Dockerfile"; }
AUTH_IMAGE=${AUTH_IMAGE:-eigenpost-auth:dev}
WEBMAIL_IMAGE=${WEBMAIL_IMAGE:-eigenpost-webmail:dev}
ADMIN_IMAGE=${ADMIN_IMAGE:-eigenpost-admin:dev}
INSTALLER_IMAGE=${INSTALLER_IMAGE:-eigenpost-installer:dev}
MOX_IMAGE=${MOX_IMAGE:-$(pin mox)}
# The version the servers install, and the next one; no release has them.
SIM_VERSION=9.0.0
SIM_NEXT=9.0.1

POSTGRES_IMAGE=$(pin postgres)
RESOLVER_IMAGE=$(pin resolver)
PROXY_IMAGE=$(pin proxy)
# The client's image, built from test/client, also runs the web site that was on the server before the
# install, and the fake Cloudflare, which names it too.
CLIENT_IMAGE=$(sed -n 's/^    image: \(eigenpost-test-client:.*\)$/\1/p' "$TEST/compose.yaml" | sort -u)

START=$(date +%s)
SUMMARY=
# What each phase took, a line each, printed at the end; PHASE is the one running, since PHASE_START.
PHASES=
PHASE=
PHASE_START=$START

sim() { docker compose -p "$SIM_PROJECT" -f "$TEST/compose.yaml" "$@"; }
# The client runs in one container for the whole test, each call a process in it: a container started
# for each call took about 1.5s, and the test makes some 150 calls.
CLIENT=$SIM_PROJECT-client
client() { docker exec "$CLIENT" /client "$@"; }
# The client's API calls go to host $1 instead of the webmail's.
client_at() {
	host=$1
	shift
	docker exec -e WEBMAIL_HOST="$host" "$CLIENT" /client "$@"
}
elapsed() { echo $(($(date +%s) - START)); }
log() { printf '\n[%4ss] %s\n' "$(elapsed)" "$*"; }
pass() {
	printf '[%4ss] PASS %s\n' "$(elapsed)" "$*"
	SUMMARY="${SUMMARY}[$(elapsed)s] PASS $*
"
}
die() {
	printf '[%4ss] FAIL %s\n' "$(elapsed)" "$*" >&2
	exit 1
}
# Ends the phase running and starts phase $1 (none when empty).
phase() {
	now=$(date +%s)
	[ -z "$PHASE" ] || PHASES="${PHASES}$(printf '%5ss to %5ss %5ss  %s' $((PHASE_START - START)) $((now - START)) $((now - PHASE_START)) "$PHASE")
"
	PHASE=$1
	PHASE_START=$now
}

cleanup() {
	status=$?
	phase ""
	if [ "$status" -ne 0 ]; then
		log "Logs of the install under test"
		sim exec -T server sh -c 'cd /opt/eigenpost 2>/dev/null && docker compose logs --tail 60 mox auth webmail setup admin' ||
			log "no install logs to show"
		log "Logs of the outside server's services and of the fake Cloudflare"
		sim exec -T outside sh -c 'cd /opt/eigenpost 2>/dev/null && docker compose logs --tail 60 auth webmail admin' ||
			log "no outside logs to show"
		log "Logs of the webmail-only server"
		sim exec -T front sh -c 'cd /opt/eigenpost 2>/dev/null && docker compose logs --tail 60 proxy auth webmail setup admin' ||
			log "no webmail-only logs to show"
		sim logs --tail 60 cloudflare || log "no fake Cloudflare logs to show"
	fi
	docker rm -f "$CLIENT" >/dev/null 2>&1 || log "no client container to remove"
	if [ -n "${KEEP:-}" ]; then
		log "KEEP is set: the simulation is still running (SIM_NET=$SIM_NET SIM_WORK=$WORK docker compose -p $SIM_PROJECT -f $TEST/compose.yaml --profile tools down -v)"
	else
		log "Teardown"
		sim --profile tools down -v --remove-orphans ||
			log "teardown failed; run: SIM_NET=$SIM_NET SIM_WORK=$WORK docker compose -p $SIM_PROJECT -f $TEST/compose.yaml --profile tools down -v"
		rm -rf "$WORK"
	fi
	printf '\n%s' "$SUMMARY"
	printf '\nPhases (start, end, duration):\n%s' "$PHASES"
	if [ "$status" -eq 0 ]; then
		printf 'All passed in %ss\n' "$(elapsed)"
	else
		printf 'FAILED after %ss\n' "$(elapsed)"
	fi
	exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# --- The zones ------------------------------------------------------------------------------------

SERIAL=1

# Writes zone $1 from its records file, with a new serial so CoreDNS reloads it. Written aside and
# renamed into place: CoreDNS reads the file every second, and one read halfway through a write loaded
# the new serial without the records after it, and never reloaded the same serial.
write_zone() {
	SERIAL=$((SERIAL + 1))
	{
		printf '%s %s.\n%s 60\n' "\$ORIGIN" "$1" "\$TTL"
		printf '@ IN SOA ns.sim. hostmaster.sim. %s 60 60 600 60\n@ IN NS ns.sim.\n' "$SERIAL"
		cat "$WORK/zones/$1.records"
	} >"$WORK/zones/db.$1.tmp"
	mv "$WORK/zones/db.$1.tmp" "$WORK/zones/db.$1"
}

# Waits until the DNS answers $2 for name $1 (a dig through the client's resolver).
await_dns() {
	tries=0
	until client_has "$1" "$2"; do
		tries=$((tries + 1))
		[ "$tries" -lt 30 ] || die "DNS did not serve $1"
		sleep 1
	done
}
client_has() {
	docker exec "$CLIENT" /client lookup "$1" "$2" >/dev/null 2>&1
}

# Waits until the install's mox on server $1 has nothing in its queue for $2: delivered, or never queued.
queue_drained() {
	tries=0
	while :; do
		queue=$(sim exec -T "$1" sh -c 'cd /opt/eigenpost && docker compose exec -T mox mox queue list') ||
			die "could not list $1's queue"
		printf '%s\n' "$queue" | grep -qF " to:$2 " || return 0
		tries=$((tries + 1))
		[ "$tries" -lt 60 ] || die "$1's queue still holds mail to $2: $queue"
		sleep 1
	done
}

# --- Preflight ------------------------------------------------------------------------------------

phase "preflight"
log "Preflight"
docker compose version >/dev/null || die "docker compose is needed"
# Eigenpost's own go by the names a release publishes them under, which the engine takes from VERSION.
published() {
	docker image inspect "$2" >/dev/null 2>&1 || die "no $2 image; build it with: make images"
	docker tag "$2" "ghcr.io/eigenpost/$1:$SIM_VERSION"
}
published auth "$AUTH_IMAGE"
published webmail "$WEBMAIL_IMAGE"
published admin "$ADMIN_IMAGE"
published installer "$INSTALLER_IMAGE"
AUTH_IMAGE=ghcr.io/eigenpost/auth:$SIM_VERSION
WEBMAIL_IMAGE=ghcr.io/eigenpost/webmail:$SIM_VERSION
ADMIN_IMAGE=ghcr.io/eigenpost/admin:$SIM_VERSION
INSTALLER_IMAGE=ghcr.io/eigenpost/installer:$SIM_VERSION
docker image inspect "$MOX_IMAGE" >/dev/null 2>&1 || docker pull "$MOX_IMAGE" || die "no $MOX_IMAGE image"
docker image inspect "$POSTGRES_IMAGE" >/dev/null 2>&1 || docker pull "$POSTGRES_IMAGE"
docker image inspect "$RESOLVER_IMAGE" >/dev/null 2>&1 || docker pull "$RESOLVER_IMAGE"
docker image inspect "$PROXY_IMAGE" >/dev/null 2>&1 || docker pull "$PROXY_IMAGE"
# The earlier release's Eigenpost; its mox, database and resolver are the ones under test.
PREVIOUS_IMAGE=
if [ -n "$PREVIOUS" ]; then
	PREVIOUS_IMAGE=$(sed -n 's/^FROM \([^ ]*\) AS webmail$/\1/p' "$PREVIOUS/images/Dockerfile")
	docker image inspect "$PREVIOUS_IMAGE" >/dev/null 2>&1 || docker pull "$PREVIOUS_IMAGE"
fi
# A pin by digest doesn't survive docker save and load, so the servers get the pinned image by a tag.
SIM_RESOLVER_IMAGE=eigenpost-sim/resolver:pinned
docker tag "$RESOLVER_IMAGE" "$SIM_RESOLVER_IMAGE"
# Built every run, from the cache after the first: a change to the client is in the next run.
sim build -q client || die "the client did not build"
docker rm -f "$CLIENT" >/dev/null 2>&1 || log "no client left from an earlier run"
sim --profile tools down -v --remove-orphans >/dev/null 2>&1 || log "nothing left from an earlier run"
rm -rf "$WORK"
mkdir -p "$WORK/zones"
# What the servers install: the bundle, as an operator downloads and unpacks it.
sh "$ROOT/scripts/bundle.sh" "$SIM_VERSION" "$WORK/eigenpost-server.tar.gz"
tar -C "$WORK" -xzf "$WORK/eigenpost-server.tar.gz"
# The simulated internet's only resolver. Docker's own would answer reverse lookups for container
# addresses with container names, hiding the PTR records the test sets.
printf 'nameserver %s.53\n' "$SIM_NET" >"$WORK/resolv.conf"

cat >"$WORK/zones/Corefile" <<EOF
example.com {
	file /zones/db.example.com {
		reload 1s
	}
	errors
}
example.org {
	file /zones/db.example.org {
		reload 1s
	}
	errors
}
example.net {
	file /zones/db.example.net {
		reload 1s
	}
	errors
}
. {
	hosts {
		$SIM_NET.40 pebble
		$SIM_NET.53 ns.sim
		$SIM_NET.30 api.cloudflare.com
	}
	errors
}
$REVERSE_ZONE {
	file /zones/db.$REVERSE_ZONE {
		reload 1s
	}
	errors
}
EOF
# Before the install, as an operator would: the mail hosts have names, and their providers have set
# reverse DNS.
printf 'mail IN A %s.10\n' "$SIM_NET" >"$WORK/zones/example.com.records"
# example.org's zone is at the fake Cloudflare, with a record of the operator's own that the install
# must leave alone.
printf 'mail IN A %s.20\n@ IN TXT "sim-site-verification=1"\n' "$SIM_NET" >"$WORK/zones/example.org.records"
# Another domain, a client's own, holding an admin host and nothing else until the install's records.
# The server front's hosts are there from the start: its install runs beside the writes to this zone.
printf 'post IN A %s.50\npost-admin IN A %s.50\n' "$SIM_NET" "$SIM_NET" >"$WORK/zones/example.net.records"
printf '10 IN PTR mail.example.com.\n20 IN PTR mail.example.org.\n' >"$WORK/zones/$REVERSE_ZONE.records"
for zone in example.com example.org example.net "$REVERSE_ZONE"; do write_zone "$zone"; done

# --- The simulated internet -----------------------------------------------------------------------

# Runs the rest of the arguments in the background with its output in work/<project>/$1.log, and
# adds it to JOBS for await_jobs.
JOBS=
job() {
	name=$1
	shift
	"$@" >"$WORK/$name.log" 2>&1 &
	JOBS="$JOBS $name:$!"
}
# Waits for every job, prints each one's output, and fails if any failed. A job runs in a subshell, so
# its PASS lines reach the summary from its output; nothing else it sets comes back.
await_jobs() {
	failed=
	for j in $JOBS; do
		wait "${j#*:}" || failed="$failed ${j%%:*}"
		cat "$WORK/${j%%:*}.log"
		passes=$(sed -n '/^\[ *[0-9]*s\] PASS /p' "$WORK/${j%%:*}.log")
		[ -z "$passes" ] || SUMMARY="${SUMMARY}${passes}
"
	done
	JOBS=
	[ -z "$failed" ] || die "failed:$failed; the output is above"
}
# Loads the image files named into server $1, one after the other.
load_into() {
	box=$1
	shift
	for f in "$@"; do sim exec -T "$box" docker load -i "/work/$f" || return 1; done
}

phase "the simulated internet"
log "Starting DNS, Pebble, the fake Cloudflare and three fresh servers, and saving the images for them meanwhile"
# The images the servers load (they have no internet), saved while the servers start.
# shellcheck disable=SC2086 # PREVIOUS_IMAGE is one image or none
job save-images docker save -o "$WORK/images.tar" "$MOX_IMAGE" "$POSTGRES_IMAGE" "$SIM_RESOLVER_IMAGE" "$PROXY_IMAGE" "$AUTH_IMAGE" "$WEBMAIL_IMAGE" "$ADMIN_IMAGE" "$INSTALLER_IMAGE" "$CLIENT_IMAGE" $PREVIOUS_IMAGE
sim up -d dns pebble cloudflare server outside front
# The client, in the background for the whole run: its calls are processes in it.
sim run -d --name "$CLIENT" --entrypoint tail client -f /dev/null >/dev/null 2>&1 || die "the client did not start"
for box in server outside front; do
	tries=0
	until sim exec -T "$box" docker info >/dev/null 2>&1; do
		tries=$((tries + 1))
		[ "$tries" -lt 60 ] || die "$box's engine did not start"
		sleep 1
	done
done
await_dns mail.example.com "$SIM_NET.10"
pass "simulated internet up"

phase "loading the images"
log "Loading the images into the three servers at once"
await_jobs
job load-server load_into server images.tar
job load-outside load_into outside images.tar
job load-front load_into front images.tar
await_jobs
rm -f "$WORK/images.tar"

phase "fresh installs and setup"
log "Starting the web site already on the server under test"
# As an existing webmail is in production: a container listening on the server's loopback only.
sim exec -T server docker run -d --name existing-site --network host --restart unless-stopped \
	"$CLIENT_IMAGE" /client serve-site 8888 >/dev/null
tries=0
until sim exec -T server wget -q -O /dev/null http://127.0.0.1:8888/; do
	tries=$((tries + 1))
	[ "$tries" -lt 30 ] || die "the existing site did not start"
	sleep 1
done
pass "existing site up on the server's loopback, port 8888"

log "Trusting Pebble"
# Pebble's own certificate, then the root it issues from, which it makes anew at every start.
sim cp pebble:/test/certs/pebble.minica.pem "$WORK/minica.pem"
client fetch https://pebble:15000/roots/0 --cafile /work/minica.pem >"$WORK/pebble-root.pem"
# The fake Cloudflare's certificate, its own authority.
tries=0
until [ -s "$WORK/cloudflare-ca.pem" ]; do
	tries=$((tries + 1))
	[ "$tries" -lt 30 ] || die "the fake Cloudflare wrote no certificate"
	sleep 1
done
cat "$WORK/minica.pem" "$WORK/pebble-root.pem" "$WORK/cloudflare-ca.pem" >"$WORK/ca.pem"
pass "test CA trusted, the fake Cloudflare's certificate with it"

# --- Releases -------------------------------------------------------------------------------------

# Where a server finds the newest release: a web server on its loopback, over its own folder
# work/<project>/release-<server>, since the servers' jobs run side by side.
RELEASES=http://127.0.0.1:8099
# Makes version $1 the newest release for server $2.
publish() {
	folder=$WORK/release-$2
	mkdir -p "$folder"
	sh "$ROOT/scripts/bundle.sh" "$1" "$folder/eigenpost-server.tar.gz"
	sh "$ROOT/scripts/release-json.sh" "$1" "$folder/eigenpost-server.tar.gz" >"$folder/release.json"
	cp "$ROOT/install.sh" "$folder/"
	chmod -R go=rX "$folder"
}
serve_releases() {
	sim exec -T "$1" docker run -d --name releases --network host -v "/work/release-$1:/release:ro" "$PROXY_IMAGE" \
		caddy file-server --root /release --listen 127.0.0.1:8099 >/dev/null
	tries=0
	until sim exec -T "$1" wget -q -O /dev/null "$RELEASES/release.json"; do
		tries=$((tries + 1))
		[ "$tries" -lt 30 ] || die "the releases are not served on $1"
		sleep 1
	done
}
publish "$SIM_VERSION" front
[ -z "$PREVIOUS" ] || publish "$SIM_VERSION" outside
ONE_LINE="wget -q -O - $RELEASES/install.sh | sh -s --"

# --- 1. Install from nothing ----------------------------------------------------------------------

# Installs on server $1, with the remaining arguments, and keeps the output in work/$1-$2.log. The shell words
# in ROAD run it, given the arguments; the engine script unless set.
# It is given the images in $INSTALL_WEBMAIL_IMAGE and $INSTALL_MOX_IMAGE when they are set. Eigenpost's own it
# otherwise names itself, from its version (the servers have no internet, so a wrong name fails to start).
install() {
	box=$1
	run=$2
	status=0
	port25=$3
	mox=${INSTALL_MOX_IMAGE:-$MOX_IMAGE}
	[ "$mox" != "$(pin mox)" ] || mox=
	shift 3
	sim exec -T \
		-e EIGENPOST_ACME_DIRECTORY=https://pebble:14000/dir \
		-e EIGENPOST_EXTRA_CA=/work/ca.pem \
		-e EIGENPOST_WEBMAIL_IMAGE="${INSTALL_WEBMAIL_IMAGE:-}" \
		-e EIGENPOST_MOX_IMAGE="$mox" \
		-e EIGENPOST_PORT25_CHECK="$port25" \
		-e EIGENPOST_FIRST_TIME_SENDER_DELAY=0s \
		-e EIGENPOST_DNS_TOKEN="${INSTALL_DNS_TOKEN:-}" \
		-e EIGENPOST_RESOLVER_FORWARD="$SIM_NET.53" \
		-e EIGENPOST_RESOLVER_IMAGE="$SIM_RESOLVER_IMAGE" \
		-e EIGENPOST_RELEASES="$RELEASES" \
		"$box" sh -c "${ROAD:-sh /src/engine.sh --yes} \"\$@\"" road "$@" >"$WORK/$box-$run.log" 2>&1 || status=$?
	cat "$WORK/$box-$run.log"
	[ "${status:-0}" -eq 0 ] || die "the install on $box failed ($status)"
	[ "$box" != front ] || return 0
	# mox looks names up through its own resolver, which asks the simulation's DNS.
	grep -q "^mox's resolver asks $SIM_NET.53 " "$WORK/$box-$run.log" || die "the install on $box set up no resolver"
	sim exec -T "$box" sh -c 'cd /opt/eigenpost && docker compose exec -T mox cat /etc/resolv.conf' |
		grep -qx 'nameserver 127.0.0.153' || die "mox on $box does not use its resolver"
}
# Runs the engine on server $1 with the remaining arguments and requires it to stop, saying $2.
refused() {
	box=$1
	want=$2
	shift 2
	if sim exec -T "$box" sh /src/engine.sh --yes "$@" >"$WORK/refused.log" 2>&1; then
		cat "$WORK/refused.log"
		die "the engine on $box took: $*"
	fi
	grep -qF -- "$want" "$WORK/refused.log" || {
		cat "$WORK/refused.log"
		die "the engine on $box refused $*, but not saying: $want"
	}
}
# Requires the install in folder $2 of server $1, mail host $3, to have the webmail as a client of mox's
# identity service and the webmail to say so.
check_identity() {
	sim exec -T "$1" sh -s "$2" "$3" <<'EOF' || die "$1's webmail does not sign in with tokens"
set -e
cd "$1"
grep -q '^EIGENPOST_IDENTITY_CLIENT_SECRET=epcs_' .env
[ "$(grep -c '^Identity:$' mox/config/mox.conf)" = 1 ]
[ "$(grep -cx 'LoopbackUnlimited: true' mox/config/mox.conf)" = 1 ]
[ "$(grep -cE '^		CardDAVHTTPS?:$' mox/config/mox.conf)" = 2 ]
[ "$(grep -c '^		eigenpost-webmail:$' mox/config/mox.conf)" = 1 ]
[ "$(grep -cxF "  identity: {url: \"http://$2:1080/identity/\", clientId: \"eigenpost-webmail\"}" config/eigenpost.yaml)" = 1 ]
! test -e mox/config/mox.conf.identity
docker compose logs 2>&1 | grep -q 'mailboxes on the bundled server sign in with tokens'
EOF
}
# The image the install's service $2 runs on server $1.
image_of() {
	sim exec -T "$1" sh -c "cd /opt/eigenpost && docker inspect --format '{{.Config.Image}}' \$(docker compose ps -q $2)"
}
# Requires each service on server $1 to have only its own secrets: the containers' environment and folders.
check_secrets() {
	sim exec -T "$1" sh -s <<'EOF' || die "$1's services can reach each other's secrets"
set -e
cd /opt/eigenpost
holds() { docker inspect --format '{{range .Config.Env}}{{println .}}{{end}}{{range .Mounts}}{{println .Source}}{{end}}' "$(docker compose ps -q "$1")" | grep -qE "$2"; }
for s in auth webmail; do if holds $s '^EIGENPOST_(MASTER_KEY|DNS_TOKEN)=|/admin-keys$'; then exit 1; fi; done
for s in webmail admin; do if holds $s '/auth-keys$'; then exit 1; fi; done
for s in auth webmail admin; do if holds $s "$(sed -n 's/^POSTGRES_PASSWORD=//p' .env)"; then exit 1; fi; done
holds admin '/admin-keys$'
holds auth '/auth-keys$'
test -s admin-keys/admin-keyset.json
if test -d mox; then test -s admin-keys/mox-admin-password; fi
test -s auth-keys/access-token-key
if ls keys config | grep -E 'admin|setup-code|access-token-key'; then exit 1; fi
EOF
}
# Requires the install on server $1 to give mox's public listener an RSA and an ECDSA host key for DANE,
# readable by mox, that mox lists TLSA records for.
check_host_keys() {
	sim exec -T "$1" sh -s <<'EOF' || die "$1's mox has no fixed host keys for DANE"
set -e
cd /opt/eigenpost/mox/config
[ "$(grep -cx '			HostPrivateKeyFiles:' mox.conf)" = 1 ]
[ "$(grep -cE '^				- hostkeys/[^/]+[.]rsa2048[.]privatekey[.]pkcs8[.]pem$' mox.conf)" = 1 ]
[ "$(grep -cE '^				- hostkeys/[^/]+[.]ecdsap256[.]privatekey[.]pkcs8[.]pem$' mox.conf)" = 1 ]
for key in $(sed -n 's|^				- \(hostkeys/.*\)$|\1|p' mox.conf); do [ "$(stat -c %u "$key")" = 50025 ]; done
cd /opt/eigenpost
[ "$(docker compose exec -T mox mox config dnsrecords "$(sed -n 's/^EIGENPOST_DOMAIN=//p' .env)" | grep -c 'TLSA 3 1 1 ')" = 2 ]
EOF
}
# Imports the zone files the server's install wrote and its log $1 names, as its operator would: each
# file's records appended to the zone the DNS serves that the file is named for.
import_zone_files() {
	grep -q '^Or import these zone files at your DNS host' "$1" || die "the install named no zone files to import"
	files=$(sim exec -T server sh -c 'cd /opt/eigenpost/dns && ls -- *.zone') || die "the install wrote no zone files"
	for f in $files; do
		zone=${f%.zone}
		[ -f "$WORK/zones/$zone.records" ] || die "a zone file for $zone, which is no zone"
		grep -qF "/opt/eigenpost/dns/$f" "$1" || die "the install did not name $f"
		sim exec -T server cat "/opt/eigenpost/dns/$f" >>"$WORK/zones/$zone.records" || die "could not read $f"
		write_zone "$zone"
	done
}
password() { sed -n 's/^Password: *//p' "$1"; }
setup_code() { sed -n 's|^Set up: *https://admin\.example\.com/setup?code=||p' "$1"; }
# Adds name $1 with address $2 to zone $3's records, as the operator does for an admin host.
add_record() {
	printf '%s. IN A %s\n' "$1" "$2" >>"$WORK/zones/$3.records"
	write_zone "$3"
}

refused outside "needs the provider's secret in EIGENPOST_DNS_TOKEN" --domain example.org --dns cloudflare
refused outside "needs EIGENPOST_DNS_SERVER" --domain example.org --dns rfc2136
refused outside "--dns takes cloudflare, hetzner, route53" --domain example.org --dns bind
sim exec -T outside sh -c '! test -e /opt/eigenpost' || die "an install refused for its DNS provider wrote files"
pass "--dns without its token, without a provider's setting, or with an unknown provider refused before anything is written"

log "Installing example.org on the outside server, unattended, its records published through Cloudflare"
if [ -n "$PREVIOUS" ]; then
	ROAD="sh /previous/install.sh --yes"
	INSTALL_WEBMAIL_IMAGE=$PREVIOUS_IMAGE
fi
INSTALL_DNS_TOKEN=$SIM_DNS_TOKEN install outside 1 "$SIM_NET.10" --domain example.org --admin bob@example.org \
	--redirect www.example.org=https://example.net/ --dns cloudflare
ROAD=
INSTALL_WEBMAIL_IMAGE=
check_identity outside /opt/eigenpost mail.example.org
check_host_keys outside
[ -n "$PREVIOUS" ] || check_secrets outside
grep -q 'Outbound port 25: BLOCKED' "$WORK/outside-1.log" || die "a closed port 25 was not reported"
BOB_PASSWORD=$(password "$WORK/outside-1.log")
[ -n "$BOB_PASSWORD" ] || die "no one-time password printed for --admin"
! grep -q 'setup?code=' "$WORK/outside-1.log" || die "an unattended install printed a setup link"
pass "outside installed with --admin: one-time password, no setup link, the identity service on; closed port 25 reported and not fatal"
! grep -q '^BEGIN DNS RECORDS$' "$WORK/outside-1.log" || die "an install with --dns printed records to copy"
grep -Eq '^published +example\.org MX 10 mail\.example\.org\.?$' "$WORK/outside-1.log" || die "the MX was not published"
! grep -Eq '^(missing|wrong|manual) ' "$WORK/outside-1.log" || die "not every record was published"
grep -qF 'sim-site-verification=1' "$WORK/zones/example.org.records" || die "publishing removed the zone's own TXT"
pass "outside's records published through the fake Cloudflare, none left to copy; the zone's own TXT untouched"

log "Refusing sites that would take the mail host or are not a plain URL"
refused server "mail.example.com is the mail host" --domain example.com --forward mail.example.com=http://127.0.0.1:8888
refused server "must start with http:// or https://" --domain example.com --forward webmail.example.net=ftp://127.0.0.1/
refused server "port 1080 is the mail server's" --domain example.com --forward webmail.example.net=http://127.0.0.1:1080
sim exec -T server sh -c '! test -e /opt/eigenpost' || die "a refused install wrote files"
pass "sites on the mail host, with a URL other than http or https, or on mox's admin port refused before anything is written"

log "Installing example.com on the server under test, with its domain and the sites already there"
install server 1 "$SIM_NET.20" --domain example.com \
	--forward webmail.example.net=http://127.0.0.1:8888 --redirect www.example.com=https://example.org/
grep -q 'Outbound port 25: open' "$WORK/server-1.log" || die "the open port 25 was not found"
grep -qF "Reverse DNS of $SIM_NET.10: mail.example.com (matches)" "$WORK/server-1.log" || die "reverse DNS not checked"
SETUP_CODE=$(setup_code "$WORK/server-1.log")
[ -n "$SETUP_CODE" ] || die "no setup link printed"
[ -z "$(password "$WORK/server-1.log")" ] || die "a password was printed without --admin"
sim exec -T server sh -c '! grep -q "^EIGENPOST_BOOTSTRAP_ADMIN_EMAIL=" /opt/eigenpost/.env' ||
	die "the install named an administrator without --admin"
[ "$(sim exec -T server cat /opt/eigenpost/admin-keys/setup-code | tr -d '[:space:]')" = "$SETUP_CODE" ] ||
	die "the printed code is not setup's"
grep -q '^Site: *https://webmail.example.net (forward to http://127.0.0.1:8888/)$' "$WORK/server-1.log" ||
	die "the forwarded site is not listed"
sim exec -T server grep -qx 'redirect www.example.com https://example.org/' /opt/eigenpost/sites.conf ||
	die "the redirect is not in sites.conf"
check_identity server /opt/eigenpost mail.example.com
check_host_keys server
check_secrets server
pass "server installed from its domain and two sites; port 25 and reverse DNS reported; setup link printed; mox's identity service on"

# --- 2. The printed records, and certificates -----------------------------------------------------

log "Importing the server's zone files"
import_zone_files "$WORK/server-1.log"
grep -q '^[^ ]*\._domainkey[[:space:]]' "$WORK/zones/example.com.records" || die "no DKIM record in the zone file"
await_dns mta-sts.example.com "$SIM_NET.10"
await_dns admin.example.com "$SIM_NET.10"
await_dns admin.example.org "$SIM_NET.20"
await_dns mta-sts.example.org "$SIM_NET.20"
pass "records in DNS: imported from the server's zone files, published by the outside server"

log "Waiting for certificates from Pebble"
client wait-https \
	https://mail.example.com/healthz https://mta-sts.example.com/.well-known/mta-sts.txt \
	https://mail.example.org/healthz https://mta-sts.example.org/.well-known/mta-sts.txt \
	https://admin.example.com/healthz https://admin.example.org/healthz
pass "certificates issued for the mail hosts and the admin hosts; the webmail and the admin app answer over HTTPS"

log "Checking which app each host serves"
client title https://mail.example.org/ "Eigenpost"
client title https://admin.example.org/ "Eigenpost administration"
client title https://mail.example.com/ "Eigenpost"
client title "https://admin.example.com/setup?code=$SETUP_CODE" "Set up Eigenpost"
pass "the setup link opens setup; the unattended install serves the webmail and the admin app"

log "Checking the sites that were on the server before"
client site https://webmail.example.net/inbox "existing site"
client redirect "https://www.example.com/some/page?x=1" "https://example.org/some/page?x=1"
pass "webmail.example.net: valid certificate, forwarded to the site on the server's loopback with its Host and the client's address in X-Forwarded-For; www.example.com redirects to example.org keeping the path"

log "Checking that only mox faces the network"
# The admin and account interfaces, plain IMAP and submission, Eigenpost's three services and the database.
client closed mail.example.com 1080 143 587 8090 8091 8092 5432
pass "admin interface, plain mail ports, auth, webmail, admin app and database closed from outside"
client sieve-starttls mail.example.com
pass "ManageSieve answers from outside on 4190, with STARTTLS and a valid certificate"

# --- 3. Setup in the browser ----------------------------------------------------------------------

log "Setting up through the link, as a browser does"
client_at admin.example.com setup-refused
ADMIN_PASSWORD=sim-$(date +%s)-admin
client_at admin.example.com setup "$SETUP_CODE" admin@example.com "$ADMIN_PASSWORD"
sim exec -T server sh -c '! test -e /opt/eigenpost/admin-keys/setup-code' || die "the setup code file outlived setup"
[ -z "$(sim exec -T server sh -c 'cd /opt/eigenpost && docker compose ps -q setup')" ] || die "setup still runs after it finished"
client title https://mail.example.com/ "Eigenpost"
client title https://admin.example.com/ "Eigenpost administration"
pass "setup refused without the code; with it the bundled server, the first administrator and the purpose set; then setup is gone, its code with it, and the admin app answers in its place"

log "An admin host added in the admin app gets its record, certificate and the admin app"
TOKEN=$(client_at admin.example.com login admin@example.com "$ADMIN_PASSWORD")
client_at admin.example.com put-setting "$TOKEN" adminHosts '{"hosts": ["admin.example.com", "manage.example.net"]}'
add_record manage.example.net "$SIM_NET.10" example.net
await_dns manage.example.net "$SIM_NET.10"
client wait-https https://admin.example.com/healthz https://manage.example.net/healthz
client title https://admin.example.com/ "Eigenpost administration"
client title https://manage.example.net/ "Eigenpost administration"
pass "manage.example.net got its certificate through mox and serves the admin app, as admin.example.com does"

# --- 3 and 4. The dashboard -----------------------------------------------------------------------

log "Adding alice@example.com as the administrator"
ALICE_PASSWORD=sim-$(date +%s)-alice
client_at admin.example.com add-mailbox "$TOKEN" alice@example.com "$ALICE_PASSWORD"
client_at admin.example.com mailboxes "$TOKEN" example.com | grep -qx alice@example.com || die "alice is not listed"
pass "administrator signed in on admin.example.com; alice@example.com added through the admin API there"
[ "$(sim exec -T server sh -c "cd /opt/eigenpost && docker compose exec -T postgres psql -t -A -U eigenpost -d eigenpost -c \"SELECT DISTINCT sign_in_kind, imap_tls_mode, imap_secret_encrypted IS NULL FROM mail_accounts\"")" = "eigenpost|none|t" ] ||
	die "the new install's mailboxes do not sign in as they should"
pass "the administrator's mailbox signs in with tokens; the webmail keeps no password"

log "Signing in as alice on the admin hosts and on the webmail"
client_at admin.example.com login-refused alice@example.com "$ALICE_PASSWORD"
client_at manage.example.net login-refused alice@example.com "$ALICE_PASSWORD"
client login alice@example.com "$ALICE_PASSWORD" >/dev/null
pass "alice refused with 403 administrator_required on both admin hosts; signs in to the webmail"
client caldav mail.example.com alice@example.com "$ALICE_PASSWORD" >/dev/null
pass "calendars from outside: /.well-known/caldav leads to CalDAV over HTTPS, alice's password opens it, a wrong one is refused"
client carddav mail.example.com alice@example.com "$ALICE_PASSWORD" >/dev/null
pass "contacts from outside: /.well-known/carddav leads to CardDAV over HTTPS, alice's password opens it, a wrong one is refused"

# --- 5 and 6. Mail out and in ---------------------------------------------------------------------

phase "mail scenarios, with the webmail-only server beside them"
# shellcheck source=test/front.sh
. "$TEST/front.sh"
job front front_server

OUT_SUBJECT="sim out $(date +%s)"
IN_SUBJECT="sim in $(date +%s)"

log "Mail from alice to the outside"
client send mail.example.com alice@example.com "$ALICE_PASSWORD" bob@example.org "$OUT_SUBJECT"
client expect mail.example.org bob@example.org "$BOB_PASSWORD" "$OUT_SUBJECT" example.com
pass "mail out arrived with DKIM, SPF and DMARC passing"

log "Mail from the outside to alice"
client send mail.example.org bob@example.org "$BOB_PASSWORD" alice@example.com "$IN_SUBJECT"
client expect mail.example.com alice@example.com "$ALICE_PASSWORD" "$IN_SUBJECT" example.org
pass "mail in arrived with DKIM, SPF and DMARC passing"

log "A wildcard certificate for example.org, proved through the DNS provider"
BOB_ADMIN_TOKEN=$(client_at admin.example.org login bob@example.org "$BOB_PASSWORD")
client_at admin.example.org order-certificate "$BOB_ADMIN_TOKEN" mail.example.org '*.example.org'
! grep -q '_acme-challenge' "$WORK/zones/example.org.records" || die "the DNS proof was left in the zone"
pass "*.example.org ordered through the admin API, proved by DNS at the fake Cloudflare, and served by mox on https://mail.example.org; the proof's TXT deleted after"

# --- Filters, auto-reply and forwarding ----------------------------------------------------------

STAMP=$(date +%s)
ALICE_TOKEN=$(client login alice@example.com "$ALICE_PASSWORD")
client filters-available "$ALICE_TOKEN"

log "Filters set through the webmail: receipts to a folder, a forward to the outside"
client set-filters "$ALICE_TOKEN" '{"rules": [
	{"id": "r1", "name": "Receipts", "on": true, "match": "all",
	 "conditions": [{"field": "subject", "op": "contains", "value": "sim receipt"}],
	 "actions": [{"type": "move", "folder": "Receipts"}]},
	{"id": "r2", "name": "Forward", "on": true, "match": "all",
	 "conditions": [{"field": "subject", "op": "contains", "value": "sim forward"}],
	 "actions": [{"type": "forward", "address": "bob@example.org"}]}]}'
client filter-delivery "$ALICE_TOKEN" alice@example.com "$ALICE_PASSWORD" Receipts \
	mail.example.org bob@example.org "$BOB_PASSWORD" "sim receipt $STAMP" "sim hello $STAMP"
pass "a message from outside filed in Receipts at delivery, never in the inbox, no new mail event for the inbox; an unfiltered one raised one"

log "Forwarding to the outside"
client send mail.example.org bob@example.org "$BOB_PASSWORD" alice@example.com "sim forward $STAMP"
client expect mail.example.org bob@example.org "$BOB_PASSWORD" "sim forward $STAMP" example.org
pass "a forwarded message reached the outside mailbox with its DKIM signature still valid"

log "The auto-reply"
client set-auto-reply "$ALICE_TOKEN" "{\"on\": true, \"subject\": \"Away $STAMP\", \"body\": \"Back on Monday.\", \"days\": 7}"
client send mail.example.org bob@example.org "$BOB_PASSWORD" alice@example.com "sim question $STAMP"
client expect mail.example.org bob@example.org "$BOB_PASSWORD" "Away $STAMP" example.com
client send mail.example.org bob@example.org "$BOB_PASSWORD" alice@example.com "sim question again $STAMP"
client expect mail.example.com alice@example.com "$ALICE_PASSWORD" "sim question again $STAMP"
# A second reply would be queued by alice's mox while it takes the message, before it answers the
# outside's mox, and mox stores a message before it answers the server sending it. So once the outside's
# queue holds nothing for alice and the server's nothing for bob, any reply is in bob's inbox. The short
# wait after it is only a margin for his IMAP to show what was stored.
queue_drained outside alice@example.com
queue_drained server bob@example.org
client count mail.example.org bob@example.org "$BOB_PASSWORD" "Away $STAMP" 1 2
client set-auto-reply "$ALICE_TOKEN" "{\"on\": false, \"subject\": \"Away $STAMP\", \"body\": \"Back on Monday.\", \"days\": 7}"
pass "the auto-reply reached the outside mailbox once for two messages, signed for example.com"

# --- 7. Upgrade -----------------------------------------------------------------------------------

# The webmail-only server's mailbox is on the outside server, which the upgrades restart.
await_jobs

phase "upgrades"

# Every file the install generated, the database excepted: mox's domains.conf changed when alice and
# the admin hosts were added, and must not change again now.
GENERATED='.env sites.conf config/eigenpost.yaml keys/keyset.json admin-keys/* auth-keys/* mox/config/mox.conf mox/config/domains.conf mox/config/adminpasswd mox/config/dkim/* mox/config/hostkeys/*'
fingerprint() { sim exec -T server sh -c "cd /opt/eigenpost && sha256sum $GENERATED"; }

log "Running the install again (the upgrade)"
fingerprint >"$WORK/before.sum"
install server 2 "$SIM_NET.20"
fingerprint >"$WORK/after.sum"
diff "$WORK/before.sum" "$WORK/after.sum" || die "the upgrade rewrote generated files"
! grep -q 'setup?code=' "$WORK/server-2.log" || die "the upgrade printed a setup code after setup"
grep -q '^Setup is finished' "$WORK/server-2.log" || die "the upgrade did not say how to sign in"
grep -q '^Admin app: *https://manage.example.net$' "$WORK/server-2.log" || die "the upgrade lost the admin hosts"
grep -q '^Site: *https://www.example.com (redirect to https://example.org/)$' "$WORK/server-2.log" ||
	die "the upgrade lost the sites"
pass "upgrade kept every generated file, sites.conf among them; no setup code printed; sign-in, the admin hosts and the sites shown"

# The upgrade's zone files hold the admin hosts set in the admin app too.
import_zone_files "$WORK/server-2.log"
await_dns manage.example.net "$SIM_NET.10"
TOKEN=$(client_at manage.example.net login admin@example.com "$ADMIN_PASSWORD")
client_at manage.example.net mailboxes "$TOKEN" example.com | grep -qx alice@example.com ||
	die "alice is gone after the upgrade"
client expect mail.example.com alice@example.com "$ALICE_PASSWORD" "$IN_SUBJECT"
client_at admin.example.com login-refused alice@example.com "$ALICE_PASSWORD"
client site https://webmail.example.net/ "existing site"
pass "after the upgrade: administrator still administrator, alice and her mail still there, the site still forwarded"

# The outside server's re-runs, beside the rollback scenarios: they touch only the outside server and
# example.org's zone, and rollback.sh waits for them before its first mail from the outside.
outside_rerun() {
	client wait-https https://mail.example.org/healthz
	# Bob signs in to the webmail now and not again: the re-run must keep him signed in.
	BOB_COOKIE=$(client_at mail.example.org login-cookie bob@example.org "$BOB_PASSWORD")
	BOB_TOKEN=$(client_at mail.example.org renew "$BOB_COOKIE")
	client_at mail.example.org account-opens "$BOB_TOKEN" bob@example.org

	refused outside "admin.example.org is an admin host" --forward admin.example.org=http://127.0.0.1:8888
	refused outside "console.example.org is an admin host" --admin-host console.example.org --redirect console.example.org=https://example.net/
	pass "a site on an admin host refused, given before or with the host"

	# As an install from before loopback was exempt and contacts were on mox: the re-run adds both, once,
	# and mox starts with them.
	sim exec -T outside sh -c "sed -i '/^LoopbackUnlimited:/d; /webmail connects from loopback/d' /opt/eigenpost/mox/config/mox.conf &&
		awk '/^\t\tCardDAVHTTPS?:\$/ { skip = 1; next } skip && /^\t\t\t/ { next } { skip = 0; print }' /opt/eigenpost/mox/config/mox.conf >/tmp/mox.conf &&
		cat /tmp/mox.conf >/opt/eigenpost/mox/config/mox.conf"
	[ "$(sim exec -T outside grep -cE '^		CardDAVHTTPS?:$' /opt/eigenpost/mox/config/mox.conf)" = 0 ] ||
		die "the test could not take CardDAV out of mox.conf"
	# As an install from before the host keys for DANE: the re-run adds them from the certificates mox
	# has, so the ECDSA key, whose certificate the clients here were served, stays the same.
	ECDSA_KEY=$(sim exec -T outside sh -c 'cat /opt/eigenpost/mox/config/hostkeys/*.ecdsap256.*' | sha256sum)
	sim exec -T outside sh -c "cd /opt/eigenpost/mox/config && rm -r hostkeys &&
		awk '!/^\t\t\tHostPrivateKeyFiles:\$/ && !/^\t\t\t\t- hostkeys\//' mox.conf >/tmp/mox.conf &&
		cat /tmp/mox.conf >mox.conf"
	! sim exec -T outside grep -q HostPrivateKeyFiles /opt/eigenpost/mox/config/mox.conf ||
		die "the test could not take the host keys out of mox.conf"
	if [ -n "$PREVIOUS" ]; then
		log "Upgrading the outside server from $PREVIOUS_IMAGE, then taking it back"
		# The earlier release's installer removed it as an old webmail image; a server with internet pulls it.
		docker save "$WEBMAIL_IMAGE" | sim exec -T outside docker load
		serve_releases outside
		sim exec -T -e EIGENPOST_RELEASES="$RELEASES" outside sh -c "$ONE_LINE" >"$WORK/outside-major.log" 2>&1 || {
			cat "$WORK/outside-major.log"
			die "the one-line install failed on $PREVIOUS_IMAGE"
		}
		grep -q 'needs steps by hand first' "$WORK/outside-major.log" || die "the one-line install did not say $PREVIOUS_IMAGE needs steps by hand"
		if sim exec -T -e EIGENPOST_RELEASES="$RELEASES" outside eigenpost upgrade >/dev/null 2>&1; then
			die "$PREVIOUS_IMAGE was upgraded without --major"
		fi
		[ "$(image_of outside backend)" = "$PREVIOUS_IMAGE" ] || die "the one-line install changed the install"
		pass "on $PREVIOUS_IMAGE the one-line install adds the eigenpost command, changes nothing else, and says the upgrade needs steps by hand"
		ROAD="eigenpost upgrade --major" install outside upgrade "$SIM_NET.10"
		check_secrets outside
		client wait-https https://mail.example.org/healthz https://admin.example.org/healthz
		client title https://admin.example.org/ "Eigenpost administration"
		client_at admin.example.org login bob@example.org "$BOB_PASSWORD" >/dev/null
		client_at mail.example.org account-opens "$(client_at mail.example.org renew "$BOB_COOKIE")" bob@example.org
		pass "$PREVIOUS_IMAGE upgraded: each service has only its own secrets, bob is still signed in to the webmail and signs in to the admin app"
		sim exec -T outside eigenpost rollback --yes >"$WORK/outside-rollback.log" 2>&1 || {
			cat "$WORK/outside-rollback.log"
			die "--rollback to $PREVIOUS_IMAGE failed"
		}
		client wait-https https://mail.example.org/healthz https://admin.example.org/healthz
		[ "$(image_of outside backend)" = "$PREVIOUS_IMAGE" ] ||
			die "--rollback did not bring $PREVIOUS_IMAGE back"
		sim exec -T outside sh -c 'cd /opt/eigenpost && test -s keys/admin-keyset.json && test -s config/mox-admin-password && ! test -e admin-keys' ||
			die "--rollback did not put the keys back where $PREVIOUS_IMAGE reads them"
		client_at admin.example.org login bob@example.org "$BOB_PASSWORD" >/dev/null
		client expect mail.example.org bob@example.org "$BOB_PASSWORD" "$OUT_SUBJECT"
		sim exec -T outside docker rm -f releases >/dev/null
		BOB_COOKIE=$(client_at mail.example.org login-cookie bob@example.org "$BOB_PASSWORD")
		pass "--rollback brought $PREVIOUS_IMAGE back, its files where it reads them, bob and his mail there"
	fi
	# An image an earlier version left: the re-run, an upgrade, removes it and keeps the ones in use.
	sim exec -T outside sh -s <<'EOF' || die "could not make an old webmail image on outside"
set -e
img=$(sed -n 's/^WEBMAIL_IMAGE=//p' /opt/eigenpost/.env)
repo=${img%%@*}
printf 'FROM %s\nLABEL eigenpost.test=old\n' "$img" | docker build -q -t "${repo%:*}:0.0.1-old" - >/dev/null
EOF
	log "Running the unattended install again with one more admin host and sites"
	install outside 2 "$SIM_NET.10" --admin-host console.example.org \
		--redirect www.example.org=https://example.net/welcome --redirect old.example.org=https://example.org/
	grep -q '^mox.conf: loopback exempt from the per-IP limits$' "$WORK/outside-2.log" ||
		die "the re-run did not exempt loopback in an older mox.conf"
	[ "$(sim exec -T outside grep -cx 'LoopbackUnlimited: true' /opt/eigenpost/mox/config/mox.conf)" = 1 ] ||
		die "the re-run's mox.conf does not exempt loopback once"
	if [ -z "$PREVIOUS" ]; then
		grep -q '^Old images removed: 1$' "$WORK/outside-2.log" || die "the re-run did not say it removed the old image"
	sim exec -T outside sh -s <<'EOF' || die "the re-run did not remove only the old webmail image"
set -e
img=$(sed -n 's/^WEBMAIL_IMAGE=//p' /opt/eigenpost/.env)
repo=${img%%@*}
if docker image inspect "${repo%:*}:0.0.1-old" >/dev/null 2>&1; then exit 1; fi
docker image inspect "$img" >/dev/null
EOF
	fi
	check_secrets outside
	grep -q '^mox.conf: contacts over CardDAV beside calendars$' "$WORK/outside-2.log" ||
		die "the re-run did not add CardDAV to an older mox.conf"
	[ "$(sim exec -T outside grep -cE '^		CardDAVHTTPS?:$' /opt/eigenpost/mox/config/mox.conf)" = 2 ] ||
		die "the re-run's mox.conf does not have CardDAV on both listeners once"
	grep -q '^mox.conf: fixed host keys for DANE$' "$WORK/outside-2.log" ||
		die "the re-run did not add host keys to an older mox.conf"
	check_host_keys outside
	[ "$(sim exec -T outside sh -c 'cat /opt/eigenpost/mox/config/hostkeys/*.ecdsap256.*' | sha256sum)" = "$ECDSA_KEY" ] ||
		die "the re-run's ECDSA host key is not the one of mox's certificate"
	pass "the re-run gave an older mox.conf host keys for DANE, the certificate's own"
	client carddav mail.example.org bob@example.org "$BOB_PASSWORD" >/dev/null
	sim exec -T outside grep -qF '"console.example.org"' /opt/eigenpost/config/eigenpost.yaml ||
		die "the new admin host is not in eigenpost.yaml"
	grep -q '^Password: *unchanged' "$WORK/outside-2.log" || die "adding an admin host changed the password"
	sim exec -T outside sed -n '/^dns:$/,/^[^ ]/p' /opt/eigenpost/config/eigenpost.yaml | grep -qx '  provider: cloudflare' ||
		die "the re-run lost the DNS provider"
	grep -Eq '^published +console\.example\.org A ' "$WORK/outside-2.log" || die "the re-run did not publish the new admin host"
	pass "the re-run kept the DNS provider and published the new admin host's and sites' records"
	await_dns console.example.org "$SIM_NET.20"
	client wait-https https://console.example.org/healthz
	client title https://console.example.org/ "Eigenpost administration"
	client title https://admin.example.org/ "Eigenpost administration"
	client_at console.example.org login bob@example.org "$BOB_PASSWORD" >/dev/null
	pass "an admin host added on a re-run gets its record, certificate and the admin app; the others stay"
	await_dns old.example.org "$SIM_NET.20"
	client redirect https://www.example.org/anything https://example.net/welcome
	client redirect "https://old.example.org/a/b?c=1" "https://example.org/a/b?c=1"
	[ "$(sim exec -T outside grep -c '^redirect ' /opt/eigenpost/sites.conf)" = 2 ] || die "sites.conf does not hold both redirects"
	pass "the re-run changed www.example.org's redirect to a page and added old.example.org's; both have certificates"
	BOB_TOKEN=$(client_at mail.example.org renew "$BOB_COOKIE")
	client_at mail.example.org account-opens "$BOB_TOKEN" bob@example.org
	pass "bob is still signed in after the re-run"

	log "Running the install once more"
	outside_fingerprint() { sim exec -T outside sh -c "cd /opt/eigenpost && sha256sum $GENERATED"; }
	outside_fingerprint >"$WORK/outside-before.sum"
	install outside 3 "$SIM_NET.10"
	outside_fingerprint >"$WORK/outside-after.sum"
	diff "$WORK/outside-before.sum" "$WORK/outside-after.sum" || die "running the install again rewrote its files"
	! grep -Eq '^(missing|wrong|manual) ' "$WORK/outside-3.log" || die "a record is not published after the last run"
	BOB_TOKEN=$(client_at mail.example.org renew "$BOB_COOKIE")
	client_at mail.example.org account-opens "$BOB_TOKEN" bob@example.org
	pass "running the install again changed none of its files, and bob is still signed in"

	log "Taking the admin app off beside the mail server, and bringing it back"
	install outside 4 "$SIM_NET.10" --remove admin
	[ -z "$(sim exec -T outside sh -c 'cd /opt/eigenpost && docker compose ps -aq admin')" ] || die "--remove admin left the admin app"
	client_at mail.example.org account-opens "$(client_at mail.example.org renew "$BOB_COOKIE")" bob@example.org
	install outside 5 "$SIM_NET.10" --add admin
	client wait-https https://admin.example.org/healthz
	client_at admin.example.org login bob@example.org "$BOB_PASSWORD" >/dev/null
	outside_fingerprint >"$WORK/outside-after.sum"
	diff "$WORK/outside-before.sum" "$WORK/outside-after.sum" || die "the admin app came back with other files"
	pass "--remove admin and --add admin beside the mail server: the webmail works without it, and it comes back as it was"
}

# Going back from an upgrade: a failed one undoes itself, and --rollback.
phase "rollback scenarios, with the outside server's re-runs beside them"
job outside-rerun outside_rerun
# shellcheck source=test/rollback.sh
. "$TEST/rollback.sh"

# --- The admin secret never shows -----------------------------------------------------------------

phase "the secrets search"
log "Searching the logs and the install's output for the mail server's admin password and the webmail's secret there"
# grep -c prints the count whatever it finds; its exit status only says whether it was zero.
leaks=$(sim exec -T server sh -c \
	"cd /opt/eigenpost && docker compose logs --no-color >/tmp/logs 2>&1 && cat /work/server-*.log >>/tmp/logs &&
		echo count=\$(grep -cF -e \"\$(cat admin-keys/mox-admin-password)\" -e epcs_ /tmp/logs)")
[ "$leaks" = count=0 ] || die "the secrets search: $leaks"
! grep -q epcs_ "$WORK"/*.log || die "an install printed the webmail's secret"
! grep -qF "$SIM_DNS_TOKEN" "$WORK"/*.log || die "an install printed the DNS provider's token"
! sim exec -T outside sh -c 'cd /opt/eigenpost && docker compose logs --no-color' 2>&1 | grep -qF "$SIM_DNS_TOKEN" ||
	die "the DNS provider's token is in the outside server's logs"
pass "neither secret is in a log line or the install's output, nor the DNS provider's token"
