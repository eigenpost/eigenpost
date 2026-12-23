# shellcheck shell=sh
# The webmail without a mail server (--webmail-only), on the server front, for a mailbox kept on the outside
# server, installed and kept as an operator does: the one-line install, the eigenpost command, its service. Sourced by run.sh, which runs front_server as a job while the outside server is idle;
# it uses run.sh's helpers and what it made.

# Runs a command on front as its operator would, with the releases of this test.
on_front() { sim exec -T -e EIGENPOST_RELEASES="$RELEASES" front "$@"; }

front_server() {
	log "Refusing a webmail-only install where it can't go"
	refused front "not with --webmail-only" --webmail-only --webmail-host post.example.net --domain example.net
	refused front "go with --webmail-only" --domain example.net --own-proxy
	sim exec -d front nc -l -p 80
	refused front "already uses port 80 or 443" --webmail-only --webmail-host post.example.net
	sim exec -T front sh -c 'killall nc; ! test -e /opt/eigenpost' || die "a refused webmail-only install wrote files"
	pass "webmail-only refused with a mail server's flags, and where a web server has port 80, before anything is written"

	log "Installing the webmail alone, with the one-line install"
	serve_releases front
	sed 's/"sha256": "[0-9a-f]*"/"sha256": "'"$(printf '%064d' 0)"'"/' "$WORK/release-front/release.json" >"$WORK/release-front/bad.json"
	mv "$WORK/release-front/release.json" "$WORK/release-front/good.json"
	mv "$WORK/release-front/bad.json" "$WORK/release-front/release.json"
	if sim exec -T -e EIGENPOST_RELEASES="$RELEASES" front sh -c "$ONE_LINE --yes" >"$WORK/refused.front.log" 2>&1; then
		die "a download with another checksum was installed"
	fi
	grep -q "doesn't match its checksum" "$WORK/refused.front.log" || die "a wrong checksum was not reported"
	sim exec -T front sh -c '! test -e /usr/local/bin/eigenpost && ! test -e /opt/eigenpost && rmdir /usr/local/lib/eigenpost' ||
		die "a refused download left something behind"
	mv "$WORK/release-front/good.json" "$WORK/release-front/release.json"
	sim exec -T front sh -c 'mkdir /opt/old && echo WEBMAIL_IMAGE=ghcr.io/eigenpost/webmail:0.19.0 >/opt/old/.env'
	if on_front sh -c "$ONE_LINE --yes --dir /opt/old" >"$WORK/refused.front.log" 2>&1; then
		die "an install from before 1.0 was taken"
	fi
	grep -q 'from before 1.0, which doesn.t upgrade' "$WORK/refused.front.log" || die "an install from before 1.0 was not named as the reason"
	{ [ "$(sim exec -T front ls -A /opt/old)" = .env ] && ! sim exec -T front test -e /usr/local/bin/eigenpost; } ||
		die "refusing an install from before 1.0 changed something"
	pass "an install from before 1.0 is refused with the way to 1.0, and nothing changes"
	# Without the administrator's password it installs, and leaves the rest to who opens the link.
	ROAD="$ONE_LINE --yes" INSTALL_LOG=1 INSTALL_STATUS=3 install front 1 "$SIM_NET.20" --services webmail --webmail-host post.example.net --admin-host post-admin.example.net
	grep -q '^Installed. The administrator opens this link' "$WORK/front-1.log" || die "setup did not say what is left to do"
	services=$(sim exec -T front sh -c 'cd /opt/eigenpost && docker compose ps --services | sort | tr "\n" " "')
	[ "$services" = "admin auth postgres proxy setup webmail " ] || die "a webmail-only install runs: $services"
	sim exec -T front sh -c 'cd /opt/eigenpost && ! test -e mox && ! grep -Eq "^(MOX|RESOLVER)_IMAGE=|^EIGENPOST_MAIL_HOST=" .env && ! grep -q "^bundled:" config/eigenpost.yaml' ||
		die "a webmail-only install set up a mail server"
	check_secrets front
	records=$(sed -n '/^BEGIN DNS RECORDS$/,/^END DNS RECORDS$/p' "$WORK/front-1.log" | sed '1d;$d' | tr -s ' ')
	[ "$records" = "post.example.net. A $SIM_NET.50
post-admin.example.net. A $SIM_NET.50" ] || die "a webmail-only install printed other records: $records"
	client wait-https https://post.example.net/healthz https://post-admin.example.net/healthz
	client title https://post.example.net/ "Eigenpost"
	client title https://post-admin.example.net/ "Set up Eigenpost"
	client closed post.example.net 25 143 587 993 8090 8091 8092 5432
	on_front eigenpost status >"$WORK/front-status.log"
	for line in "^Eigenpost $SIM_VERSION in /opt/eigenpost\$" '^This is the newest version' \
		'^Set up: https://post-admin.example.net/setup?code=' '^webmail  *Up'; do
		grep -q "$line" "$WORK/front-status.log" || die "eigenpost status lacks $line: $(cat "$WORK/front-status.log")"
	done
	on_front sh -c "$ONE_LINE" | grep -q 'already' || die "the one-line install on an install did not say it is there"
	pass "the webmail alone from one line, a wrong checksum refused: no mox, its own certificates, both apps over HTTPS, the services closed from outside"

	log "Setting it up with a mailbox on the outside server"
	code=$(sed -n 's|^Set up: *https://post-admin\.example\.net/setup?code=||p' "$WORK/front-1.log")
	[ -n "$code" ] || die "the webmail-only install printed no setup link"
	refused front "setup isn't finished" --remove admin
	client_at post-admin.example.net setup "$code" bob@example.org "$BOB_PASSWORD" mail.example.org
	client title https://post-admin.example.net/ "Eigenpost administration"
	client_at post-admin.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	cookie=$(client_at post.example.net login-cookie bob@example.org "$BOB_PASSWORD")
	token=$(client_at post.example.net renew "$cookie")
	client_at post.example.net account-opens "$token" bob@example.org
	subject="sim front $(date +%s)"
	client_at post.example.net webmail-send "$token" bob@example.org bob@example.org "$subject"
	client expect mail.example.org bob@example.org "$BOB_PASSWORD" "$subject"
	pass "set up with bob@example.org's mail server: he signs in on both apps, reads and sends"

	log "Upgrading it, putting it behind another web server, and going back"
	front_files() { sim exec -T front sh -c 'cd /opt/eigenpost && sha256sum .env Caddyfile config/* keys/* admin-keys/* auth-keys/*'; }
	front_files >"$WORK/front-before.sum"
	ROAD="eigenpost setup --yes" install front 2 "$SIM_NET.20"
	front_files >"$WORK/front-after.sum"
	diff "$WORK/front-before.sum" "$WORK/front-after.sum" || die "running the webmail-only install again rewrote its files"
	client wait-https https://post.example.net/healthz
	client_at post.example.net account-opens "$(client_at post.example.net renew "$cookie")" bob@example.org
	pass "a webmail-only install runs again without its flags: files unchanged, bob still signed in"
	ROAD="eigenpost setup --yes" install front 3 "$SIM_NET.20" --own-proxy
	client closed post.example.net 80 443
	grep -q '^  https://post.example.net to http://127.0.0.1:8090$' "$WORK/front-3.log" || die "--own-proxy did not say what to pass on"
	on_front eigenpost rollback --yes >"$WORK/front-rollback.log" 2>&1 || {
		cat "$WORK/front-rollback.log"
		die "--rollback of a webmail-only install failed"
	}
	client wait-https https://post.example.net/healthz https://post-admin.example.net/healthz
	client_at post.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	pass "--own-proxy frees ports 80 and 443 and says what to pass on; --rollback brings the install's own HTTPS back"

	log "Taking the admin app off, and bringing it back"
	refused front "--add and --remove take admin" --remove webmail
	ROAD="eigenpost remove" install front 4 "$SIM_NET.20" admin
	# Off stays off on a run without flags.
	ROAD="eigenpost setup --yes" install front 5 "$SIM_NET.20"
	services=$(sim exec -T front sh -c 'cd /opt/eigenpost && docker compose ps -a --services | grep -vx migrate | sort | tr "\n" " "')
	[ "$services" = "auth postgres proxy webmail " ] || die "without the admin app the install runs: $services"
	grep -q '^Admin app: *off; to bring it back: eigenpost add admin' "$WORK/front-5.log" || die "the run without the admin app did not say how to bring it back"
	client wait-https https://post.example.net/healthz
	client_at post.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	ROAD="eigenpost add" install front 6 "$SIM_NET.20" admin
	client wait-https https://post-admin.example.net/healthz
	client_at post-admin.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	front_files >"$WORK/front-after.sum"
	diff "$WORK/front-before.sum" "$WORK/front-after.sum" || die "the admin app came back with other files"
	pass "--remove admin takes only the admin app off, refused before setup is finished, and it stays off; --add admin brings it back as it was"

	log "Upgrading to $SIM_NEXT with the command, going back, then from the admin app"
	publish "$SIM_NEXT" front
	next_images() {
		on_front sh -c "for s in auth webmail admin installer; do docker tag ghcr.io/eigenpost/\$s:$SIM_VERSION ghcr.io/eigenpost/\$s:$SIM_NEXT; done"
	}
	# The version the install runs, and whose command is on the path.
	front_runs() {
		[ "$(image_of front webmail)" = "ghcr.io/eigenpost/webmail:$1" ] &&
			[ "$(on_front readlink /usr/local/lib/eigenpost/current)" = "$1" ] &&
			on_front eigenpost status | grep -q "^Eigenpost $1 in"
	}
	next_images
	on_front eigenpost status | grep -q "^Version $SIM_NEXT is out: eigenpost upgrade" || die "eigenpost status did not offer $SIM_NEXT"
	ROAD="eigenpost upgrade" install front 7 "$SIM_NET.20"
	front_runs "$SIM_NEXT" || die "eigenpost upgrade did not bring $SIM_NEXT"
	client wait-https https://post.example.net/healthz https://post-admin.example.net/healthz
	client_at post.example.net account-opens "$(client_at post.example.net renew "$cookie")" bob@example.org
	on_front eigenpost upgrade | grep -q 'This is the newest version' || die "a second upgrade did not say there is none"
	# A new major version is asked about, with its notes.
	cp "$WORK/release-front/release.json" "$WORK/next.json"
	sed 's/"version": "[^"]*"/"version": "10.0.0"/; s/"autoFrom": "[^"]*"/"autoFrom": "10.0.0"/' "$WORK/next.json" >"$WORK/release-front/release.json"
	if on_front sh -c 'echo no | eigenpost upgrade' >"$WORK/front-major.log" 2>&1; then die "a major version was not asked about"; fi
	grep -q 'Eigenpost 10.0.0 is a new major version; read its notes first: http' "$WORK/front-major.log" || die "a major version: $(cat "$WORK/front-major.log")"
	front_runs "$SIM_NEXT" || die "a refused major version changed something"
	cp "$WORK/next.json" "$WORK/release-front/release.json"
	on_front eigenpost rollback --yes >"$WORK/front-rollback.log" 2>&1 || {
		cat "$WORK/front-rollback.log"
		die "eigenpost rollback failed"
	}
	front_runs "$SIM_VERSION" || die "eigenpost rollback did not bring $SIM_VERSION and its command back"
	pass "eigenpost upgrade brings the next version, bob still signed in; a major version is asked about; rollback brings the one before back, its command with it"

	# This server has no systemd: the loop starts the service, and again after an upgrade, which it ends by leaving.
	next_images
	sim exec -d -e EIGENPOST_RELEASES="$RELEASES" -e EIGENPOST_ACME_DIRECTORY=https://pebble:14000/dir \
		-e EIGENPOST_EXTRA_CA=/work/ca.pem front sh -c 'while :; do eigenpost serve >>/work/front-serve.log 2>&1; sleep 1; done'
	tries=0
	until on_front test -S /run/eigenpost/eigenpost.sock; do
		tries=$((tries + 1))
		[ "$tries" -lt 30 ] || die "the service did not start: $(cat "$WORK/front-serve.log")"
		sleep 1
	done
	on_front docker run --rm --user 1000:1000 --network none -v /run/eigenpost:/run/eigenpost "$CLIENT_IMAGE" /client service-refused /run/eigenpost/eigenpost.sock ||
		die "the service answers any user"
	mounted=$(on_front sh -c "cd /opt/eigenpost && docker compose config --format json" | jq -r '[.services | to_entries[] | select(any(.value.volumes[]?; .source == "/run/eigenpost")) | .key] | join(" ")')
	[ "$mounted" = admin ] || die "the service's socket is given to: $mounted"
	client_at post-admin.example.net admin-upgrade bob@example.org "$BOB_PASSWORD" "$SIM_NEXT" || die "the admin app did not upgrade: $(cat "$WORK/front-serve.log")"
	tries=0
	until front_runs "$SIM_NEXT"; do
		tries=$((tries + 1))
		[ "$tries" -lt 60 ] || die "the service did not bring $SIM_NEXT: $(cat "$WORK/front-serve.log")"
		sleep 1
	done
	client wait-https https://post.example.net/healthz https://post-admin.example.net/healthz
	client_at post.example.net account-opens "$(client_at post.example.net renew "$cookie")" bob@example.org
	pass "an administrator verifies again and upgrades from the admin app, whose activity log has it; only that app has the service's socket, which answers no other user"
}
