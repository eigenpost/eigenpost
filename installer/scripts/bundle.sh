#!/bin/sh
# Makes eigenpost-server.tar.gz, a release as a server gets it: install.sh, the eigenpost command for each
# kind of machine, the engine script with everything it reads, and VERSION, by which they know Eigenpost's own
# images. A release and the install's test both make it with this. Needs Go.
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
(cd "$installer" && cp -R install.sh engine.sh compose.yaml images mail docs README.md ../LICENSE "$work/eigenpost-server/")
for arch in amd64 arm64; do
	(cd "$installer/.." && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -ldflags="-s -w" \
		-o "$work/eigenpost-server/bin/eigenpost-$arch" ./installer/server/cmd/eigenpost)
done
echo "$version" >"$work/eigenpost-server/VERSION"
chmod -R u=rwX,go=rX "$work/eigenpost-server"
tar -C "$work" --owner=0 --group=0 -czf "$out" eigenpost-server
