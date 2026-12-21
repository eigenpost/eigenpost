#!/bin/sh
# Prints release.json, the manifest a release publishes beside its bundle: the images it installs, from which
# version it upgrades by itself, and the bundle's checksum.
#   scripts/release-json.sh 2.1.0 eigenpost-server.tar.gz
set -eu

version=$1
archive=$2
printf '%s' "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' || {
	echo "not a version: $version" >&2
	exit 1
}
images=$(
	for service in auth webmail admin installer; do echo "$service ghcr.io/eigenpost/$service:$version"; done
	sed -n 's/^FROM \([^ ]*\) AS \(.*\)$/\2 \1/p' "$(dirname "$0")/../images/Dockerfile"
)
images=$(printf '%s\n' "$images" | sed 's/^\([^ ]*\) \(.*\)$/    "\1": "\2"/; $!s/$/,/')

# A new major version needs steps by hand first, so an older major never upgrades to it by itself.
cat <<EOF
{
  "version": "$version",
  "autoFrom": "${version%%.*}.0.0",
  "notes": "https://github.com/eigenpost/eigenpost/releases/tag/v$version",
  "archive": "https://github.com/eigenpost/eigenpost/releases/download/v$version/eigenpost-server.tar.gz",
  "sha256": "$(sha256sum "$archive" | cut -d ' ' -f 1)",
  "images": {
$images
  }
}
EOF
