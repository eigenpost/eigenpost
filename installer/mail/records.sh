# shellcheck shell=sh
# The mail server's last part of engine.sh: the DNS records, published through the provider or shown to
# set by hand. It uses engine.sh's settings and functions.

step "DNS records"
say "Reverse DNS (PTR) of each address must be $MAIL_HOST; your server provider sets that, not your DNS"
say "provider."
say ""
if grep -q '^dns:' "$yaml"; then
	# Published through the provider: each record and its state; a wrong one is only listed.
	dns_failed=
	dns_states=$(compose run --rm --no-deps -T admin dns publish </dev/null) || dns_failed=1
	say "$dns_states"
	say ""
	if printf '%s\n' "$dns_states" | grep -q '^wrong '; then
		say "Records marked wrong were left as they are; fix them in the admin app's domain health."
	fi
	if printf '%s\n' "$dns_states" | grep -q '^manual '; then
		say "Records marked manual are in no zone the token reaches; set them at your DNS provider."
	fi
	if [ -n "$dns_failed" ]; then
		say "Some records could not be published (above); run eigenpost setup again, or fix them in the admin"
		say "app's domain health."
	fi
else
	say "Set these at your DNS provider."
	say ""
	say "BEGIN DNS RECORDS"
	address_records "$MAIL_HOST $WEB_ADMIN_HOSTS $SITE_HOSTS"
	compose exec -T mox mox config dnsrecords "$DOMAIN" ||
		say "; mox could not print the records now; run: $ENGINE compose -f $DIR/compose.yaml exec mox mox config dnsrecords $DOMAIN"
	say "END DNS RECORDS"
	# The same records as zone files, one per zone, written by the admin app into dns/ on this machine.
	say ""
	mkdir -p "$DIR/dns"
	rm -f "$DIR/dns/"*.zone
	chown 65532:65532 "$DIR/dns"
	if compose run --rm --no-deps -T -v "$DIR/dns:/dns" admin dns export -o /dns </dev/null >/dev/null &&
		ls "$DIR/dns/"*.zone >/dev/null 2>&1; then
		say "Or import these zone files at your DNS host, each into its zone:"
		for f in "$DIR/dns/"*.zone; do say "  $f"; done
	else
		say "The zone files could not be written now; run eigenpost setup again for them in $DIR/dns."
	fi
fi
