# The walk's part of the dev mox (mail/compose.yaml), run inside its container by `make walk-setup` and
# `make walk-setup-down`: sh -s add|remove <walk-mox.sh.
#
# add: the sites a real install writes in domains.conf, web handlers that forward every path: the webmail's,
# named eigenpost, here webmail.walk.localhost, and the admin app's, here admin.walk.localhost, which the admin
# app copies for each host it adds; and the mail domain, walk.example.org. Idempotent.
#
# remove: every web handler for a *.walk.localhost host (that site, and the admin hosts copied
# from it), and the mailboxes and domain a walk creates at walk.example.org, so the next walk starts
# from nothing. The dev stack's own handlers, domains and mailboxes are left as they are.
set -eu

dir=/mox/localserve
conf=$dir/domains.conf
host=webmail.walk.localhost
admin=admin.walk.localhost
domain=walk.example.org
T=$(printf '\t')

# Replaces domains.conf with $1 in one step, which mox picks up on its next look at the file's time; a
# file mox wouldn't load is put back.
replace() {
	cp "$conf" "$conf.walk-old"
	mv "$1" "$conf"
	if ! mox -config "$dir/mox.conf" config test >/dev/null; then
		mv "$conf.walk-old" "$conf"
		echo "walk-mox: mox refused the changed domains.conf; it is left as it was" >&2
		exit 1
	fi
	rm "$conf.walk-old"
}

case "${1:-}" in
add)
	grep -qxF "$T$domain:" "$conf" ||
		mox -config "$dir/mox.conf" config domain add "$domain" "postmaster@$domain" postmaster
	if grep -qxF "$T${T}Domain: $host" "$conf"; then
		exit 0
	fi
	cp "$conf" "$conf.walk"
	grep -q '^WebHandlers:$' "$conf.walk" || echo 'WebHandlers:' >>"$conf.walk"
	# First in the list, as the install puts them. Plain HTTP: the dev mox has no certificates. The handlers'
	# names are stored names: installed mox configurations hold them.
	awk -v host="$host" -v admin="$admin" '
		function site(name, domain, url) {
			print "\t-"
			print "\t\tLogName: " name
			print "\t\tDomain: " domain
			print "\t\tPathRegexp: ^/"
			print "\t\tDontRedirectPlainHTTP: true"
			print "\t\tWebForward:"
			print "\t\t\tURL: " url
		}
		{ print }
		/^WebHandlers:$/ {
			site("eigenpost-admin-" admin, admin, "http://walk-admin:8080/")
			site("eigenpost", host, "http://walk-webmail:8080/")
		}
	' "$conf.walk" >"$conf.walk-new"
	rm "$conf.walk"
	replace "$conf.walk-new"
	echo "walk-mox: $host and $admin forward to the walk"
	;;
remove)
	# The aliases setup makes for the administrator, who can't go while one leads to them.
	for alias in abuse postmaster; do
		if awk -v d="$T$domain:" -v a="$T$T$T$alias:" '$0 == d { in_d = 1; next } /^\t[^\t]/ || /^[^\t]/ { in_d = 0 } in_d && $0 == a { found = 1 } END { exit !found }' "$conf"; then
			mox -config "$dir/mox.conf" config alias rm "$alias@$domain"
		fi
	done
	# In the order mox allows, as the dashboard removes a domain: the mailboxes, the postmaster's address,
	# the domain, then the postmaster, which takes the domain's reports until the domain goes.
	accounts=$(mox -config "$dir/mox.conf" config account list)
	for account in $accounts; do
		case $account in
		"postmaster@$domain") ;;
		*@"$domain") mox -config "$dir/mox.conf" config account rm "$account" ;;
		esac
	done
	if grep -qxF "$T$domain:" "$conf"; then
		if grep -qF "$T$T${T}postmaster@$domain:" "$conf"; then
			mox -config "$dir/mox.conf" config address rm "postmaster@$domain"
		fi
		mox -config "$dir/mox.conf" config domain rm "$domain"
	fi
	case " $accounts " in
	*[[:space:]]"postmaster@$domain"[[:space:]]*) mox -config "$dir/mox.conf" config account rm "postmaster@$domain" ;;
	esac
	# Last: mox looks at the file about once a second, and a change of its own before that writes back the old sites.
	# Each handler is a "<tab>-" line and the more indented lines under it; the list ends at the first
	# line that isn't indented. The WebHandlers key goes too when no handler is left under it.
	awk '
		function flush() {
			if (item != "" && !drop) kept = kept item
			item = ""; drop = 0
		}
		function close_list() {
			flush()
			if (kept != "") printf "WebHandlers:\n%s", kept
			inlist = 0; kept = ""
		}
		/^WebHandlers:$/ { inlist = 1; next }
		inlist && /^\t-$/ { flush(); item = $0 "\n"; next }
		inlist && /^\t/ {
			item = item $0 "\n"
			if ($0 ~ /^\t\tDomain: ([^ ]*\.)?walk\.localhost$/) drop = 1
			next
		}
		inlist { close_list() }
		{ print }
		END { if (inlist) close_list() }
	' "$conf" >"$conf.walk-new"
	if cmp -s "$conf" "$conf.walk-new"; then
		rm "$conf.walk-new"
	else
		replace "$conf.walk-new"
		echo "walk-mox: the walk's sites are gone"
	fi
	;;
*)
	echo "usage: sh -s add|remove <walk-mox.sh" >&2
	exit 2
	;;
esac
