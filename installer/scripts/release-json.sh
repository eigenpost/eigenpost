#!/bin/sh
# Prints release.json, the manifest a release publishes beside its archive: what it installs, from which
# version it upgrades by itself, and the archive's checksum.
#   scripts/release-json.sh v2.1.0 eigenpost-server.tar.gz
set -eu

tag=$1
archive=$2
version=${tag#v}
printf '%s' "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' || {
	echo "not a release tag: $tag" >&2
	exit 1
}
pins=$(dirname "$0")/../images/Dockerfile
pin() { sed -n "s/^FROM \([^ ]*\) AS $1\$/\1/p" "$pins"; }
eigenpost=$(pin webmail)
eigenpost=${eigenpost##*:}
for service in auth admin; do
	case $(pin "$service") in
	*:"$eigenpost") ;;
	*)
		echo "images/Dockerfile pins $service at another version than the webmail's $eigenpost" >&2
		exit 1
		;;
	esac
done
images=$(sed -n 's/^FROM \([^ ]*\) AS \(.*\)$/    "\2": "\1"/p' "$pins" | sed '$!s/$/,/')

# A new major version needs steps by hand first, so an older major never upgrades to it by itself.
cat <<EOF
{
  "version": "$version",
  "eigenpost": "$eigenpost",
  "autoFrom": "${version%%.*}.0.0",
  "notes": "https://github.com/eigenpost/server/releases/tag/$tag",
  "archive": "https://github.com/eigenpost/server/releases/download/$tag/eigenpost-server.tar.gz",
  "sha256": "$(sha256sum "$archive" | cut -d ' ' -f 1)",
  "images": {
$images
  }
}
EOF
