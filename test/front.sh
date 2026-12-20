# shellcheck shell=sh
# The webmail without a mail server (install.sh --webmail-only), on the server front, for a mailbox kept on
# the outside server. Sourced by run.sh, which runs front_server as a job while the outside server is idle;
# it uses run.sh's helpers and what it made.

front_server() {
	log "Refusing a webmail-only install where it can't go"
	refused front "not with --webmail-only" --webmail-only --webmail-host post.example.net --domain example.net
	refused front "go with --webmail-only" --domain example.net --own-proxy
	sim exec -d front nc -l -p 80
	refused front "already uses port 80 or 443" --webmail-only --webmail-host post.example.net
	sim exec -T front sh -c 'killall nc; ! test -e /opt/eigenpost' || die "a refused webmail-only install wrote files"
	pass "webmail-only refused with a mail server's flags, and where a web server has port 80, before anything is written"

	log "Installing the webmail alone"
	install front 1 "$SIM_NET.20" --webmail-only --webmail-host post.example.net --admin-host post-admin.example.net
	services=$(sim exec -T front sh -c 'cd /opt/eigenpost && docker compose ps --services | sort | tr "\n" " "')
	[ "$services" = "admin auth postgres proxy webmail " ] || die "a webmail-only install runs: $services"
	sim exec -T front sh -c 'cd /opt/eigenpost && ! test -e mox && ! grep -Eq "^(MOX|RESOLVER)_IMAGE=|^EIGENPOST_MAIL_HOST=" .env && ! grep -q "^bundled:" config/eigenpost.yaml' ||
		die "a webmail-only install set up a mail server"
	check_secrets front
	records=$(sed -n '/^BEGIN DNS RECORDS$/,/^END DNS RECORDS$/p' "$WORK/front-1.log" | sed '1d;$d' | tr -s ' ')
	[ "$records" = "post.example.net. A $SIM_NET.50
post-admin.example.net. A $SIM_NET.50" ] || die "a webmail-only install printed other records: $records"
	client wait-https https://post.example.net/healthz https://post-admin.example.net/healthz
	client title https://post.example.net/ "Eigenpost"
	client title https://post-admin.example.net/ "Eigenpost administration"
	client closed post.example.net 25 143 587 993 8090 8091 8092 5432
	pass "the webmail alone: no mox, its own certificates, both apps over HTTPS, the services closed from outside"

	log "Setting it up with a mailbox on the outside server"
	code=$(sed -n 's|^Set up: *https://post-admin\.example\.net/setup?code=||p' "$WORK/front-1.log")
	[ -n "$code" ] || die "the webmail-only install printed no setup link"
	refused front "setup isn't finished" --remove admin
	token=$(client_at post-admin.example.net setup "$code" bob@example.org "$BOB_PASSWORD" mail.example.org)
	client_at post-admin.example.net setup-step signin
	client_at post-admin.example.net put-setting "$token" access '{"rules": [{"match": "example.org", "signIn": true, "addAccount": true}, {"match": "*", "signIn": false, "addAccount": false}], "blocklist": []}'
	client_at post-admin.example.net finish-setup "$token"
	client_at post-admin.example.net setup-closed "$code"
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
	install front 2 "$SIM_NET.20"
	front_files >"$WORK/front-after.sum"
	diff "$WORK/front-before.sum" "$WORK/front-after.sum" || die "running the webmail-only install again rewrote its files"
	client wait-https https://post.example.net/healthz
	client_at post.example.net account-opens "$(client_at post.example.net renew "$cookie")" bob@example.org
	pass "a webmail-only install runs again without its flags: files unchanged, bob still signed in"
	install front 3 "$SIM_NET.20" --own-proxy
	client closed post.example.net 80 443
	grep -q '^  https://post.example.net to http://127.0.0.1:8090$' "$WORK/front-3.log" || die "--own-proxy did not say what to pass on"
	sim exec -T front sh /src/install.sh --rollback --yes >"$WORK/front-rollback.log" 2>&1 || {
		cat "$WORK/front-rollback.log"
		die "--rollback of a webmail-only install failed"
	}
	client wait-https https://post.example.net/healthz https://post-admin.example.net/healthz
	client_at post.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	pass "--own-proxy frees ports 80 and 443 and says what to pass on; --rollback brings the install's own HTTPS back"

	log "Taking the admin app off, and bringing it back"
	refused front "--add and --remove take admin" --remove webmail
	install front 4 "$SIM_NET.20" --remove admin
	# Off stays off on a run without flags.
	install front 5 "$SIM_NET.20"
	services=$(sim exec -T front sh -c 'cd /opt/eigenpost && docker compose ps -a --services | grep -vx migrate | sort | tr "\n" " "')
	[ "$services" = "auth postgres proxy webmail " ] || die "without the admin app the install runs: $services"
	grep -q '^Admin app: *off; to bring it back: sh install.sh --add admin' "$WORK/front-5.log" || die "the run without the admin app did not say how to bring it back"
	client wait-https https://post.example.net/healthz
	client_at post.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	install front 6 "$SIM_NET.20" --add admin
	client wait-https https://post-admin.example.net/healthz
	client_at post-admin.example.net login bob@example.org "$BOB_PASSWORD" >/dev/null
	front_files >"$WORK/front-after.sum"
	diff "$WORK/front-before.sum" "$WORK/front-after.sum" || die "the admin app came back with other files"
	pass "--remove admin takes only the admin app off, refused before setup is finished, and it stays off; --add admin brings it back as it was"
}
