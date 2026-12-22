# shellcheck shell=sh
# The mail server's part of engine.sh, which reads this file when the install has one: mox's resolver,
# the checks of this server's network, and mox's configuration. It uses engine.sh's settings and functions.

# mox looks names up through a resolver of its own that checks DNSSEC signatures: with it mox trusts a
# signed domain's MX and can check a receiving server's certificate against its DANE records, where
# the system's resolver checks nothing. Its own loopback address keeps it clear of a resolver the
# system already runs on 127.0.0.53 or 127.0.0.1. Both files are this bundle's, written on every run.
step "Resolver"
RESOLVER=127.0.0.153
mkdir -p "$DIR/resolver"
{
	say "# Written by eigenpost setup and upgrade; mox's DNS resolver."
	say "server:"
	say "${T}interface: $RESOLVER"
	say "${T}access-control: 127.0.0.0/8 allow"
	say "${T}chroot: \"\""
	say "${T}username: \"unbound\""
	say "${T}directory: \"/etc/unbound\""
	say "${T}use-syslog: no"
	say "${T}logfile: \"\""
	say "${T}hide-identity: yes"
	say "${T}hide-version: yes"
	say "${T}prefetch: yes"
	if [ -n "${EIGENPOST_RESOLVER_FORWARD:-}" ]; then
		say "${T}module-config: \"iterator\""
		say "${T}do-not-query-localhost: no"
		# Test networks use the documentation addresses, whose reverse names unbound otherwise answers
		# itself, with none.
		for zone in 2.0.192 100.51.198 113.0.203; do
			say "${T}local-zone: \"$zone.in-addr.arpa.\" nodefault"
		done
		say "forward-zone:"
		say "${T}name: \".\""
		say "${T}forward-addr: $EIGENPOST_RESOLVER_FORWARD"
	else
		# The root's key, kept current by the image at each start; the reasons for a failed check go to
		# mox, which shows them.
		say "${T}auto-trust-anchor-file: \"/etc/unbound/root.key\""
		say "${T}ede: yes"
		say "${T}val-log-level: 2"
	fi
	say "remote-control:"
	say "${T}control-enable: yes"
	say "${T}control-interface: /run/unbound.ctl"
} >"$DIR/resolver/unbound.conf"
# trust-ad: mox takes the resolver's word that an answer's signatures checked out.
printf '# Written by eigenpost setup and upgrade.\nnameserver %s\noptions edns0 trust-ad\n' "$RESOLVER" >"$DIR/resolver/resolv.conf"
chmod 644 "$DIR/resolver/unbound.conf" "$DIR/resolver/resolv.conf"
compose up -d --force-recreate resolver >/dev/null
tries=0
until compose exec -T resolver unbound-control status >/dev/null 2>&1; do
	tries=$((tries + 1))
	[ "$tries" -lt 30 ] || die "mox's DNS resolver did not start; see: $ENGINE compose -f $DIR/compose.yaml logs resolver"
	sleep 2
done
if [ -n "${EIGENPOST_RESOLVER_FORWARD:-}" ]; then
	say "mox's resolver asks $EIGENPOST_RESOLVER_FORWARD and checks no signatures"
# -v: unbound-host marks an answer (secure) only when asked to say how it checked.
elif compose exec -T resolver unbound-host -v -r -D -t NS com. 2>&1 | grep -q '(secure)$'; then
	say "mox's resolver checks DNSSEC signatures"
else
	die "mox's DNS resolver could not look up and check com.; outbound DNS (UDP and TCP port 53) may be blocked"
fi

# --- Checks: reported, never fatal ----------------------------------------------------------------

step "Checks"
# mox's image has the tools for both checks, so the host needs none.
moxrun() { compose run --rm --no-deps -T "$@"; }

port25_host=${PORT25_CHECK%:*}
port25_port=25
[ "$port25_host" = "$PORT25_CHECK" ] || port25_port=${PORT25_CHECK##*:}
banner=$(moxrun --entrypoint sh mox -c "sleep 5 | nc -w 10 $port25_host $port25_port 2>/dev/null | head -n 1" 2>/dev/null || true)
case $banner in
220*) say "Outbound port 25: open ($port25_host answered)" ;;
*) say "Outbound port 25: BLOCKED or unreachable ($port25_host did not answer). Mail to other servers will" \
	"wait in the queue until your provider opens port 25." ;;
esac

check_ips=${PUBLIC_IP:-$IPS}
for ip in $check_ips; do
	is_private "$ip" && say "Address $ip is private: pass --public-ip if this server is behind NAT."
	# nslookup asks the DNS alone; a lookup through the system would answer from /etc/hosts first.
	names=$(moxrun --entrypoint nslookup mox "$ip" 2>/dev/null | sed -n 's/.*name = //p' | tr '\n' ' ' || true)
	case " $names " in
	*" $MAIL_HOST "* | *" $MAIL_HOST. "*) say "Reverse DNS of $ip: $MAIL_HOST (matches)" ;;
	"  ") say "Reverse DNS of $ip: none. Ask your provider to set it to $MAIL_HOST; other servers may refuse mail." ;;
	*) say "Reverse DNS of $ip: ${names% } (does NOT match $MAIL_HOST). Ask your provider to set it to $MAIL_HOST." ;;
	esac
done

# mox sends from every address it listens on, and other servers check each against SPF, which names
# $MAIL_HOST (mx, a). An address $MAIL_HOST doesn't point to fails SPF without a word: an IPv6 address
# without its AAAA record is the usual one. When the name already points here (DNS is in place), such
# an address stays out of a new mox.conf; with mox.conf kept, it is said plainly. A name that doesn't
# point here yet (a new server, or a move before the DNS switch) changes nothing.
DNS_IPS=$IPS
forward=$(for type in a aaaa; do
	moxrun --entrypoint nslookup mox "-type=$type" "$MAIL_HOST" 2>/dev/null |
		sed -n '/^Name:/,$s/^Address:[[:space:]]*//p'
done | tr '\n' ' ' || true)
points_here=
for ip in ${PUBLIC_IP:-$IPS}; do
	case " $forward " in *" $ip "*) points_here=1 ;; esac
done
if [ -n "$points_here" ]; then
	kept=
	for ip in ${PUBLIC_IP:-$IPS}; do
		case " $forward " in *" $ip "*) kept="$kept $ip"; continue ;; esac
		case $ip in *:*) record="$MAIL_HOST AAAA $ip" ;; *) record="$MAIL_HOST A $ip" ;; esac
		if [ -f "$DIR/mox/config/mox.conf" ]; then
			grep -q -- "- $ip\$" "$DIR/mox/config/mox.conf" &&
				say "Address $ip: mox sends mail from it, but $MAIL_HOST doesn't point to it, so that mail" \
					"fails SPF. Add this DNS record: $record"
		elif [ -z "$PUBLIC_IP" ]; then
			say "Address $ip: left out, because $MAIL_HOST doesn't point to it and mail sent from it" \
				"would fail SPF. To use it, add this DNS record: $record, then add $ip under" \
				"Listeners > public > IPs in $DIR/mox/config/mox.conf and restart mox."
		fi
	done
	[ -n "$PUBLIC_IP" ] || [ -f "$DIR/mox/config/mox.conf" ] || IPS=${kept# }
fi

# --- mox ------------------------------------------------------------------------------------------

step "Mail server"
MOXCONF=$DIR/mox/config

if [ -n "$EXTRA_CA" ] && ! [ -f "$MOXCONF/extra-ca.pem" ]; then
	cp "$EXTRA_CA" "$MOXCONF/extra-ca.pem"
fi

# Two DKIM keys from mox's own command, as mox itself makes them: one signs, the other is a spare to
# switch to by a config change.
# The key file for selector suffix $1 (a or b), by name only; nothing when there is none yet.
dkim_key() {
	for f in "$MOXCONF"/dkim/*"$1._domainkey.$DOMAIN.rsa2048.privatekey.pkcs8.pem"; do
		[ -f "$f" ] && basename "$f" && return
	done
	return 0
}
year=$(date +%Y)
for s in a b; do
	if [ -z "$(dkim_key "$s")" ]; then
		key=$MOXCONF/dkim/$year$s._domainkey.$DOMAIN.rsa2048.privatekey.pkcs8.pem
		moxrun mox mox dkim genrsa >"$key.tmp"
		mv "$key.tmp" "$key"
	fi
done
dkim_a=$(dkim_key a)
dkim_b=$(dkim_key b)
selector_a=${dkim_a%%._domainkey.*}
selector_b=${dkim_b%%._domainkey.*}

# ManageSieve, for the webmail's filters and auto-reply: on 4190 with STARTTLS for mail apps, and plain
# on loopback for the webmail, like its IMAP. Calendars over CalDAV and contacts over CardDAV: HTTPS on
# the public listener for phones and apps, plain HTTP on loopback, beside the admin interface, for the
# webmail.
dav_listeners() {
	for dav in CalDAV CardDAV; do
		if [ "$1" = public ]; then
			say "${T}${T}${dav}HTTPS:"
			say "${T}${T}${T}Enabled: true"
		else
			say "${T}${T}${dav}HTTP:"
			say "${T}${T}${T}Enabled: true"
			say "${T}${T}${T}Port: 1080"
		fi
	done
}
# Installs from before contacts were on mox serve CalDAV only: each listener's CalDAV gets a CardDAV
# beside it, on the same port, at CardDAV's own path. Reads mox.conf $1, writes the result.
carddav_beside_caldav() {
	awk '
	function flush() {
		if (head != "") {
			print head
			for (i = 1; i <= n; i++) if (body[i] !~ /^\t\t\tPath:/) print body[i]
		}
		head = ""
		n = 0
	}
	head != "" && /^\t\t\t/ { body[++n] = $0; print; next }
	{ flush() }
	/^\t\tCalDAVHTTPS?:$/ { print; head = $0; sub(/CalDAV/, "CardDAV", head); next }
	{ print }
	END { flush() }
	' "$1"
}
sieve_listener() {
	say "${T}${T}ManageSieve:"
	say "${T}${T}${T}Enabled: true"
	[ "$1" = public ] || say "${T}${T}${T}NoRequireSTARTTLS: true"
}

# The webmail reaches mox on loopback for all its people at once: without this, mox's per-IP limits on
# connections, requests and failed sign-ins count them as one client and refuse it, and so everyone. Only
# programs on this machine come from loopback: mox runs on the host network, behind no proxy.
loopback_unlimited() {
	say "# The webmail connects from loopback for all its people; it limits sign-in attempts itself."
	say "LoopbackUnlimited: true"
}
if [ -f "$MOXCONF/mox.conf" ]; then
	say "mox.conf kept"
	# Older installs lack it; one the operator set either way stays as it is.
	if ! grep -q '^LoopbackUnlimited:' "$MOXCONF/mox.conf"; then
		loopback_unlimited >>"$MOXCONF/mox.conf"
		MOXCONF_CHANGED=1
		say "mox.conf: loopback exempt from the per-IP limits"
	fi
	if ! grep -q "^${T}${T}CardDAVHTTPS\{0,1\}:\$" "$MOXCONF/mox.conf" &&
		grep -q "^${T}${T}CalDAVHTTPS\{0,1\}:\$" "$MOXCONF/mox.conf"; then
		carddav_beside_caldav "$MOXCONF/mox.conf" >"$MOXCONF/mox.conf.new"
		# Written into the file, not moved over it: mox reads mox.conf as its own user, so it keeps its owner.
		cat "$MOXCONF/mox.conf.new" >"$MOXCONF/mox.conf"
		rm "$MOXCONF/mox.conf.new"
		MOXCONF_CHANGED=1
		say "mox.conf: contacts over CardDAV beside calendars"
	fi
else
	{
		say "# Written once by eigenpost setup. mox reads it at start; edit, then restart mox."
		say "DataDir: ../data"
		say "User: $MOX_UID"
		say "LogLevel: info"
		say "Hostname: $MAIL_HOST"
		say "AdminPasswordFile: adminpasswd"
		if [ -f "$MOXCONF/extra-ca.pem" ]; then
			say "TLS:"
			say "${T}CA:"
			say "${T}${T}AdditionalToSystem: true"
			say "${T}${T}CertFiles:"
			say "${T}${T}${T}- extra-ca.pem"
		fi
		say "ACME:"
		say "${T}acme:"
		say "${T}${T}DirectoryURL: $ACME_DIRECTORY"
		say "${T}${T}ContactEmail: ${ADMIN:-$POSTMASTER}"
		say "Listeners:"
		say "${T}public:"
		say "${T}${T}IPs:"
		for ip in $IPS; do say "${T}${T}${T}- $ip"; done
		if [ -n "$PUBLIC_IP" ]; then
			say "${T}${T}NATIPs:"
			say "${T}${T}${T}- $PUBLIC_IP"
		fi
		say "${T}${T}TLS:"
		say "${T}${T}${T}ACME: acme"
		say "${T}${T}SMTP:"
		say "${T}${T}${T}Enabled: true"
		if [ -n "$FIRST_TIME_SENDER_DELAY" ]; then
			say "${T}${T}${T}FirstTimeSenderDelay: $FIRST_TIME_SENDER_DELAY"
		fi
		say "${T}${T}Submissions:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}IMAPS:"
		say "${T}${T}${T}Enabled: true"
		sieve_listener public
		say "${T}${T}AutoconfigHTTPS:"
		say "${T}${T}${T}Enabled: true"
		dav_listeners public
		say "${T}${T}MTASTSHTTPS:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}WebserverHTTP:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}WebserverHTTPS:"
		say "${T}${T}${T}Enabled: true"
		say "# The webmail's side: loopback only. Plain IMAP, submission and ManageSieve never leave this"
		say "# machine, and the admin interface is never on a public address. mox's own webmail and account"
		say "# pages are off, so the public site is the webmail's alone."
		say "${T}internal:"
		say "${T}${T}IPs:"
		say "${T}${T}${T}- 127.0.0.1"
		say "${T}${T}IMAP:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}${T}NoRequireSTARTTLS: true"
		sieve_listener internal
		say "${T}${T}Submission:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}${T}NoRequireSTARTTLS: true"
		say "${T}${T}AccountHTTP:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}${T}Port: 1080"
		say "${T}${T}${T}Path: /account/"
		dav_listeners internal
		say "${T}${T}AdminHTTP:"
		say "${T}${T}${T}Enabled: true"
		say "${T}${T}${T}Port: 1080"
		say "Postmaster:"
		say "${T}Account: $POSTMASTER"
		say "${T}Mailbox: Postmaster"
		say "HostTLSRPT:"
		say "${T}Account: $POSTMASTER"
		say "${T}Mailbox: TLSRPT"
		say "${T}Localpart: tlsreports"
		loopback_unlimited
	} >"$MOXCONF/mox.conf"
	MOXCONF_WRITTEN=1
	say "mox.conf written"
fi

# A web handler named $2 that forwards host $1 to port $3 here: the webmail's or the admin app's. mox
# gets each handler's host a certificate at its first request.
web_handler() {
	say "${T}-"
	say "${T}${T}LogName: $2"
	say "${T}${T}Domain: $1"
	say "${T}${T}PathRegexp: ^/"
	say "${T}${T}WebForward:"
	say "${T}${T}${T}URL: http://127.0.0.1:$3/"
	say "${T}${T}${T}ResponseHeaders:"
	say "${T}${T}${T}${T}Strict-Transport-Security: max-age=31536000"
}

# An account as mox's own AccountAdd makes it, except that its person may choose their own password.
account() {
	say "${T}$1:"
	say "${T}${T}Domain: $DOMAIN"
	say "${T}${T}Destinations:"
	say "${T}${T}${T}$1: nil"
	say "${T}${T}RejectsMailbox: Rejects"
	say "${T}${T}JunkFilter:"
	say "${T}${T}${T}Threshold: 0.95"
	say "${T}${T}${T}Params:"
	say "${T}${T}${T}${T}Onegrams: true"
	say "${T}${T}${T}${T}MaxPower: 0.01"
	say "${T}${T}${T}${T}TopWords: 10"
	say "${T}${T}${T}${T}IgnoreWords: 0.1"
	say "${T}${T}${T}${T}RareWords: 2"
	say "${T}${T}AutomaticJunkFlags:"
	say "${T}${T}${T}Enabled: true"
	say "${T}${T}${T}JunkMailboxRegexp: ^(junk|spam)"
	say "${T}${T}${T}NeutralMailboxRegexp: ^(inbox|neutral|postmaster|dmarc|tlsrpt|rejects)"
	say "${T}${T}SubjectPass:"
	say "${T}${T}${T}Period: 12h0m0s"
}

if [ -f "$MOXCONF/domains.conf" ]; then
	say "domains.conf kept"
else
	{
		say "# Written once by eigenpost setup; from then on mox and the dashboard keep it."
		say "Domains:"
		say "${T}$DOMAIN:"
		say "${T}${T}LocalpartCatchallSeparator: +"
		say "${T}${T}DKIM:"
		say "${T}${T}${T}Selectors:"
		say "${T}${T}${T}${T}$selector_a:"
		say "${T}${T}${T}${T}${T}Expiration: 72h"
		say "${T}${T}${T}${T}${T}PrivateKeyFile: dkim/$dkim_a"
		say "${T}${T}${T}${T}$selector_b:"
		say "${T}${T}${T}${T}${T}Expiration: 72h"
		say "${T}${T}${T}${T}${T}PrivateKeyFile: dkim/$dkim_b"
		say "${T}${T}${T}Sign:"
		say "${T}${T}${T}${T}- $selector_a"
		# Reports go to the domain's postmaster account, as for a domain the dashboard adds.
		say "${T}${T}DMARC:"
		say "${T}${T}${T}Localpart: dmarcreports"
		say "${T}${T}${T}Account: $POSTMASTER"
		say "${T}${T}${T}Mailbox: DMARC"
		say "${T}${T}MTASTS:"
		say "${T}${T}${T}PolicyID: $(date -u +%Y%m%dT%H%M%S)"
		say "${T}${T}${T}Mode: enforce"
		say "${T}${T}${T}MaxAge: 24h0m0s"
		say "${T}${T}${T}MX:"
		say "${T}${T}${T}${T}- $MAIL_HOST"
		say "${T}${T}TLSRPT:"
		say "${T}${T}${T}Localpart: tlsreports"
		say "${T}${T}${T}Account: $POSTMASTER"
		say "${T}${T}${T}Mailbox: TLSRPT"
		say "Accounts:"
		account "$POSTMASTER"
		if [ -n "$ADMIN" ] && [ "$ADMIN" != "$POSTMASTER" ]; then account "$ADMIN"; fi
		say "# The mail host's web requests go to the webmail, the admin hosts' to the admin app; mox answers"
		say "# ACME, MTA-STS and autoconfig itself, before these handlers."
		say "# Handlers named site-<host> are the other web sites, from sites.conf."
		say "WebHandlers:"
		# The admin app copies this handler, named eigenpost, for the web addresses it adds to the webmail.
		web_handler "$MAIL_HOST" eigenpost 8090
	} >"$MOXCONF/domains.conf"
	say "domains.conf written"
fi
# Admin hosts get their handlers here, on the first run as on later ones that add a host. A new one
# goes first in the list; mox reloads domains.conf when it changes. eigenpost-admin-<host> is the
# name the admin app also gives the handlers it adds.
for host in $ADMIN_HOSTS; do
	grep -qF "LogName: eigenpost-admin-$host" "$MOXCONF/domains.conf" && continue
	grep -q '^WebHandlers:$' "$MOXCONF/domains.conf" || say "WebHandlers:" >>"$MOXCONF/domains.conf"
	web_handler "$host" "eigenpost-admin-$host" 8091 >"$MOXCONF/handler.tmp"
	sed -i "/^WebHandlers:\$/r $MOXCONF/handler.tmp" "$MOXCONF/domains.conf"
	rm "$MOXCONF/handler.tmp"
	say "admin host $host added to mox"
done

# Fixed host keys for DANE, an RSA 2048 and an ECDSA P-256, from mox's own command: mox asks its
# certificates for these keys, so the TLSA records made from them stay right across renewals. Where mox
# has a certificate already, the command keeps its key, so records match the certificate in use. Made
# once and never replaced here: a new key needs its new record published first. An install whose public
# listener has no ACME certificates, or that names host keys already, is left as it is.
public_acme() { awk '/^\t[^\t]/ { p = ($0 == "\tpublic:") } p && /^\t\t\tACME: / { f = 1 } END { exit !f }' "$1"; }
if ! grep -q 'HostPrivateKeyFiles:' "$MOXCONF/mox.conf" && public_acme "$MOXCONF/mox.conf"; then
	made=$(moxrun mox mox config ensureacmehostprivatekeys </dev/null) || die "mox made no host keys"
	# The files mox wrote for the public listener; it names each listener after its keys.
	host_keys=$(printf '%s\n' "$made" | awk '
		/^Wrote host private key: / { n = split($NF, part, "/"); keys = keys " hostkeys/" part[n]; next }
		/^Ensure Listener "public" / { print substr(keys, 2); exit }
		/^Ensure Listener / { keys = "" }')
	[ -n "$host_keys" ] || die "mox made no host keys for the public listener"
	awk -v keys="$host_keys" '
		/^\t[^\t]/ { p = ($0 == "\tpublic:") }
		{ print }
		p && /^\t\t\tACME: / {
			print "\t\t\tHostPrivateKeyFiles:"
			n = split(keys, key, " ")
			for (i = 1; i <= n; i++) print "\t\t\t\t- " key[i]
			p = 0
		}' "$MOXCONF/mox.conf" >"$MOXCONF/mox.conf.new"
	# Written into the file, not moved over it, so it keeps its owner; the keys get the folder's owner,
	# since mox reads them as its own user.
	cat "$MOXCONF/mox.conf.new" >"$MOXCONF/mox.conf"
	rm "$MOXCONF/mox.conf.new"
	chown -R "$(stat -c %u:%g "$MOXCONF")" "$MOXCONF/hostkeys"
	[ -n "${MOXCONF_WRITTEN:-}" ] || MOXCONF_CHANGED=1
	say "mox.conf: fixed host keys for DANE"
	unset made host_keys
fi

# Replaces file $2 with file $1 in one step, keeping $2's owner and mode: mox reads domains.conf as its
# own user and reloads it when it changes.
replace_file() {
	chown "$(stat -c %u:%g "$2")" "$1"
	chmod "$(stat -c %a "$2")" "$1"
	mv "$1" "$2"
}

# Until 1.0 the webmail's address answered for the admin hosts too.
awk '
	/^\t-$/ { admin = 0 }
	/^\t\tLogName: eigenpost-admin-/ { admin = 1 }
	admin && $0 == "\t\t\tURL: http://127.0.0.1:8090/" { sub(/8090/, "8091") }
	{ print }
' "$DOMAINS_CONF" >"$MOXCONF/domains.conf.new"
if cmp -s "$DOMAINS_CONF" "$MOXCONF/domains.conf.new"; then
	rm "$MOXCONF/domains.conf.new"
else
	replace_file "$MOXCONF/domains.conf.new" "$DOMAINS_CONF"
	say "domains.conf: the admin hosts go to the admin app"
fi

# The web handler domains.conf should hold for site $1 ("kind|host|URL"), named site-<host>. Redirects
# are handlers too, not mox's WebDomainRedirects: the webmail saves mox's web server without those when
# the admin app's hosts change, which would drop them.
site_entry() {
	kind=${1%%|*} rest=${1#*|}
	host=${rest%%|*} url=${rest#*|}
	split_url "$kind" "$host" "$url"
	say "${T}-"
	say "${T}${T}LogName: site-$host"
	say "${T}${T}Domain: $host"
	say "${T}${T}PathRegexp: ^/"
	if [ "$kind" = forward ]; then
		# mox passes the Host header on as it came and sets X-Forwarded-For, -Host and -Proto.
		say "${T}${T}WebForward:"
		say "${T}${T}${T}URL: $url"
	else
		# Without a path the request's path and query go along; mox's redirect URL takes no path, so
		# one given replaces every request's.
		say "${T}${T}WebRedirect:"
		say "${T}${T}${T}BaseURL: $URL_BASE"
		if [ "$URL_PATH" != / ]; then
			say "${T}${T}${T}OrigPathRegexp: ^/.*\$"
			say "${T}${T}${T}ReplacePath: $URL_PATH"
		fi
	fi
}

# The handlers named site-$2 in domains.conf on stdin: with $1 show, those handlers; with $1 drop, the
# file without them.
site_entries() {
	awk -v mode="$1" -v host="$2" '
		function end_item() {
			if (mine) shown = shown item
			else if (mode == "drop") printf "%s", item
			item = ""
			mine = 0
		}
		substr($0, 1, 1) != "\t" {
			if (handlers) end_item()
			handlers = ($0 == "WebHandlers:")
			if (mode == "drop") print
			next
		}
		handlers {
			if ($0 == "\t-") end_item()
			item = item $0 "\n"
			if ($0 == "\t\tLogName: site-" host) mine = 1
			next
		}
		mode == "drop" { print }
		END {
			if (handlers) end_item()
			if (mode == "show") printf "%s", shown
		}
	'
}

# Each site goes into mox's web server unless it is there as it should be; a changed one replaces
# what was there for its host. New entries go first, like the admin hosts'.
for site in $SITES; do
	rest=${site#*|}
	host=${rest%%|*}
	what="${site%%|*} to ${rest#*|}"
	site_entry "$site" >"$MOXCONF/site.tmp"
	if [ "$(site_entries show "$host" <"$DOMAINS_CONF")" = "$(cat "$MOXCONF/site.tmp")" ]; then
		rm "$MOXCONF/site.tmp"
		continue
	fi
	site_entries drop "$host" <"$DOMAINS_CONF" >"$MOXCONF/domains.conf.new"
	grep -q '^WebHandlers:$' "$MOXCONF/domains.conf.new" || say "WebHandlers:" >>"$MOXCONF/domains.conf.new"
	sed -i "/^WebHandlers:\$/r $MOXCONF/site.tmp" "$MOXCONF/domains.conf.new"
	rm "$MOXCONF/site.tmp"
	replace_file "$MOXCONF/domains.conf.new" "$DOMAINS_CONF"
	say "site $host set in mox: $what"
done

# One administrator password, two forms: the admin app reads it in plain, mox reads its bcrypt hash.
# Until 1.0 it was in config/, and the admin's keys in keys/, which the other services read.
if [ -f "$DIR/config/mox-admin-password" ]; then
	mv "$DIR/config/mox-admin-password" "$DIR/admin-keys/mox-admin-password"
	say "mox administrator password moved to admin-keys/"
fi
if [ -f "$DIR/keys/admin-keyset.json" ]; then
	mv "$DIR/keys/admin-keyset.json" "$DIR/admin-keys/admin-keyset.json"
	say "admin-keyset.json moved to admin-keys/"
fi
rm -f "$DIR/keys/setup-code"
if [ -f "$DIR/admin-keys/mox-admin-password" ]; then
	say "mox administrator password kept"
else
	admin_pw=$(rand_hex 24)
	printf '%s\n' "$admin_pw" | moxrun mox mox setadminpassword >/dev/null
	printf '%s' "$admin_pw" >"$DIR/admin-keys/mox-admin-password"
	unset admin_pw
	say "mox administrator password written"
fi
chown 65532:65532 "$DIR/admin-keys/mox-admin-password"
chmod 400 "$DIR/admin-keys/mox-admin-password"
