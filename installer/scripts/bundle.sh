#!/bin/sh
# Makes eigenpost-server.tar.gz, what an operator downloads: the install script with everything it reads, and
# VERSION, by which it knows Eigenpost's own images. A release and the install's test both make it with this.
#   scripts/bundle.sh 1.2.3 eigenpost-server.tar.gz
set -eu

version=$1
out=$2
printf '%s' "$version" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' || {
	echo "not a version: $version" >&2
	exit 1
}
installer=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/eigenpost-server"
(cd "$installer" && cp -R install.sh compose.yaml images mail docs README.md ../LICENSE "$work/eigenpost-server/")
echo "$version" >"$work/eigenpost-server/VERSION"
chmod -R u=rwX,go=rX "$work/eigenpost-server"
tar -C "$work" --owner=0 --group=0 -czf "$out" eigenpost-server
