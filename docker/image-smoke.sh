#!/bin/sh
# Starts the four built images the way the production stack does, on an empty Postgres: `migrate` brings
# the database up and makes each service's user, setup starts and makes the keys, auth and the webmail
# start with their own, the admin app waits for setup and starts once it is over, and /healthz, the pages,
# and auth through each answer. It catches an image that builds but doesn't run.
# Usage: docker/image-smoke.sh <auth image> <webmail image> <admin image> <installer image>
set -eu

usage='usage: docker/image-smoke.sh <auth image> <webmail image> <admin image> <installer image>'
auth=${1:?$usage}
webmail=${2:?$usage}
admin=${3:?$usage}
installer=${4:?$usage}
name=eigenpost-smoke-$$
work=$(mktemp -d)
db="$name-pg:5432/eigenpost?sslmode=disable"
# A throwaway key: the keyset made below and this run's database are discarded at the end.
master=$(head -c 32 /dev/urandom | base64)

cleanup() {
	status=$?
	if [ "$status" -ne 0 ]; then
		for service in setup admin auth webmail; do
			echo "--- $service log"
			docker logs "$name-$service" 2>&1 | tail -40 || true
		done
	fi
	docker rm -f "$name-webmail" "$name-auth" "$name-admin" "$name-setup" "$name-pg" >/dev/null 2>&1 || true
	docker network rm "$name" >/dev/null 2>&1 || true
	rm -rf "$work"
	exit "$status"
}
trap cleanup EXIT INT TERM

# answers <service> [<title> [<host>]]: its /healthz answers and, given a title, / is its own page, asked for at
# <host>, with the theme script every page loads.
answers() {
	port=$(docker port "$name-$1" 8080/tcp | head -1 | sed 's/.*://')
	tries=0
	until curl -fsS -o /dev/null "http://127.0.0.1:$port/healthz"; do
		tries=$((tries + 1))
		[ "$tries" -lt 30 ] || { echo "$1: /healthz did not answer"; exit 1; }
		sleep 1
	done
	[ -n "${2:-}" ] || return 0
	curl -fsS -H "Host: ${3:-mail.example.com}" "http://127.0.0.1:$port/" | grep -q "<title>$2</title>" || { echo "$1: its page is not served"; exit 1; }
	curl -fsS -H "Host: ${3:-mail.example.com}" "http://127.0.0.1:$port/theme-init.js" | grep -q classList || { echo "$1: it has no theme script"; exit 1; }
}
# auth_through <service> <host>: auth answers through it that nobody is signed in.
auth_through() {
	status=$(curl -s -o /dev/null -w '%{http_code}' -H "Host: $2" "http://127.0.0.1:$port/api/v1/auth/session")
	[ "$status" = 401 ] || { echo "$1: auth answered $status through it, not 401"; exit 1; }
}

docker network create "$name" >/dev/null
docker run -d --name "$name-pg" --network "$name" \
	-e POSTGRES_USER=eigenpost -e POSTGRES_PASSWORD=eigenpost -e POSTGRES_DB=eigenpost postgres:16-alpine >/dev/null
# Ask over TCP, not the socket: on first start the image runs a temporary server on the socket only, which
# answers ready and then restarts, so a socket check can pass while the network port still refuses.
tries=0
until docker exec "$name-pg" pg_isready -h 127.0.0.1 -U eigenpost -d eigenpost >/dev/null 2>&1; do
	tries=$((tries + 1))
	[ "$tries" -lt 60 ] || { echo "postgres did not start"; exit 1; }
	sleep 1
done

echo "--- migrate"
migrate() {
	docker run --rm --network "$name" -e EIGENPOST_DATABASE_URL="postgres://eigenpost:eigenpost@$db" \
		-e EIGENPOST_AUTH_DATABASE_URL="postgres://auth:auth@$db" \
		-e EIGENPOST_WEBMAIL_DATABASE_URL="postgres://webmail:webmail@$db" \
		-e EIGENPOST_ADMIN_DATABASE_URL="postgres://admin:admin@$db" "$1" migrate
}
migrate "$admin"
migrate "$auth" | grep "already at version" # not -q, which stops reading before migrate has finished

# start <service> <image> <mount> [<database user>]
start() {
	user=${4:-$1}
	docker run -d --name "$name-$1" --network "$name" -p 127.0.0.1::8080 -v "$3" \
		-e EIGENPOST_ADDR=:8080 -e EIGENPOST_DATABASE_URL="postgres://$user:$user@$db" -e EIGENPOST_MASTER_KEY="$master" \
		-e EIGENPOST_KEYSET_FILE=/keys/keyset.json -e EIGENPOST_COOKIE_SECURE=false \
		-e EIGENPOST_AUTH_URL="http://$name-auth:8080" -e EIGENPOST_DATA_DIR=/data --tmpfs /data:mode=1777 "$2" >/dev/null
}

echo "--- setup"
# The images run as the distroless nonroot user, which must be able to write the keys.
chmod 777 "$work"
start setup "$installer" "$work:/keys" admin
answers setup "Set up Eigenpost"
start admin "$admin" "$work:/keys"

echo "--- auth"
start auth "$auth" "$work/keyset.json:/keys/keyset.json:ro"
answers auth

echo "--- admin"
docker logs "$name-admin" 2>&1 | grep "waiting for setup"
# As the last step of setup leaves it.
docker exec "$name-pg" psql -q -U eigenpost -d eigenpost \
	-c "INSERT INTO operator_settings (key, value) VALUES ('adminHosts', '{\"hosts\": [\"admin.example.com\"]}')" \
	-c "UPDATE setup_state SET step = 'done', finished_at = now(), code_hash = NULL"
answers admin "Eigenpost administration" admin.example.com
auth_through admin admin.example.com
docker restart "$name-setup" >/dev/null
[ "$(docker wait "$name-setup")" = 0 ] || { echo "setup did not end once it was over"; exit 1; }

echo "--- webmail"
start webmail "$webmail" "$work/keyset.json:/keys/keyset.json:ro"
answers webmail "Eigenpost"
auth_through webmail mail.example.com
echo "images $auth, $webmail, $admin and $installer run"
