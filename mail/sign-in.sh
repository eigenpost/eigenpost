# shellcheck shell=sh
# The mail server's second part of install.sh, read once everything runs: the webmail signs people in to
# mox with tokens. It uses install.sh's settings and functions.

# Eigenpost signs people in to mox with tokens from mox's identity service and keeps no password. It
# is the service's client eigenpost-webmail: mox.conf has a hash of the client's secret, .env the secret.
# The service goes on at mox first, and the webmail is told of it once mox offers the tokens' sign-in
# (XOAUTH2) on loopback, where the webmail reaches it: the operator file must never name a client mox
# doesn't know.
IDENTITY_CLIENT=eigenpost-webmail
identity_client() {
	say "${T}${T}$IDENTITY_CLIENT:"
	say "${T}${T}${T}Name: Eigenpost webmail"
	say "${T}${T}${T}SecretHash: $identity_hash"
}
# Whether every protocol the webmail uses on loopback offers XOAUTH2.
tokens_offered() {
	for ask in "143 a1 CAPABILITY" "587 EHLO localhost" "4190 CAPABILITY"; do
		compose exec -T mox sh -c "(sleep 1; printf '${ask#* }\\r\\n'; sleep 1) | nc -w 5 127.0.0.1 ${ask%% *}" </dev/null 2>/dev/null |
			grep -q XOAUTH2 || return 1
	done
}
restart_mox() {
	compose restart mox >/dev/null
	await "mox" compose exec -T mox mox config account list
}
# mox reads mox.conf only at start, and compose doesn't restart a mox whose image is the same.
[ -z "${MOXCONF_CHANGED:-}" ] || restart_mox
yaml=$DIR/config/eigenpost.yaml
# A run interrupted below left its copy of mox.conf: that is the file as it was.
[ ! -f "$MOXCONF/mox.conf.identity" ] || mv "$MOXCONF/mox.conf.identity" "$MOXCONF/mox.conf"
if ! sed -n '/^bundled:$/,/^[^ ]/p' "$yaml" | grep -q '^  identity:'; then
	made=$(moxrun mox mox config identity client add "$IDENTITY_CLIENT" "Eigenpost webmail")
	identity_secret=$(printf '%s\n' "$made" | sed -n 's/^[[:space:]]*\(epcs_[A-Za-z0-9_-]*\)$/\1/p')
	identity_hash=$(printf '%s\n' "$made" | sed -n 's/^[[:space:]]*SecretHash: //p')
	if [ -z "$identity_secret" ] || [ -z "$identity_hash" ]; then die "mox made no client secret for the webmail"; fi
	# With its owner: mox reads mox.conf as its own user, and the copy may go back.
	cp -p "$MOXCONF/mox.conf" "$MOXCONF/mox.conf.identity"
	{
		say "# The webmail signs people in with tokens and keeps no password."
		say "Identity:"
		say "${T}Clients:"
		identity_client
	} >>"$MOXCONF/mox.conf"
	# A mox that doesn't come back ends only the subshell, so mox.conf still goes back below.
	if ! { moxrun mox mox config test >/dev/null 2>&1 && (restart_mox) && tokens_offered; }; then
		mv "$MOXCONF/mox.conf.identity" "$MOXCONF/mox.conf"
		restart_mox
		die "mox did not offer sign-in with tokens on loopback after its identity service went on; mox.conf is as it was"
	fi
	rm "$MOXCONF/mox.conf.identity"
	set_env_value EIGENPOST_IDENTITY_CLIENT_SECRET "$identity_secret" \
		"The webmail's secret at mox's identity service; mox.conf has its hash."
	identity_yaml="  identity: {url: \"http://$MAIL_HOST:1080/identity/\", clientId: \"$IDENTITY_CLIENT\"}"
	sed -i "/^bundled:\$/,/^[^ ]/ s|^\(  smtp: .*\)\$|\1\n$identity_yaml|" "$yaml"
	chown 65532:65532 "$yaml"
	chmod 400 "$yaml"
	# Made anew, not restarted: their environment has the secret now.
	# shellcheck disable=SC2086 # a list of services
	compose up -d --no-deps --force-recreate $SERVICES >/dev/null 2>&1
	await_services
	config_changed=
	say "The webmail signs in to mox with tokens: mox.conf, .env and eigenpost.yaml have its client $IDENTITY_CLIENT"
	unset made identity_secret identity_hash
fi
