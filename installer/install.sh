#!/bin/sh
# Puts Eigenpost on a Linux server and starts its setup:
#   curl -fsSL https://github.com/eigenpost/eigenpost/releases/latest/download/install.sh | sh
#
# It downloads the newest release, checks it, and hands over to the eigenpost command in it, which stays on
# the server for upgrades and prints the link to setup in the browser. With options, which are eigenpost
# setup's, it sets everything up right away instead:
#   curl -fsSL … | sh -s -- --domain example.com --admin alice@example.com
#
# In an unpacked release (eigenpost-server.tar.gz) it installs that one and downloads nothing.
#
# For tests, EIGENPOST_RELEASES is where the release's files are instead of GitHub.
set -eu

die() {
	printf 'eigenpost: %s\n' "$*" >&2
	exit 1
}
# $1 a file of the release, $2 where to put it.
download() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL -o "$2" "$RELEASES/$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$RELEASES/$1"
	else
		die "curl or wget is needed"
	fi || die "could not download $RELEASES/$1"
}

# A function called on the last line, so a download of this script that breaks off runs nothing.
main() {
	[ "$(id -u)" -eq 0 ] || die "run this as root, as in: curl … | sudo sh"
	[ "$(uname -s)" = Linux ] || die "Eigenpost runs on Linux"
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	aarch64 | arm64) arch=arm64 ;;
	*) die "Eigenpost runs on x86-64 and ARM64, not on $(uname -m)" ;;
	esac
	docker info >/dev/null 2>&1 || podman info >/dev/null 2>&1 ||
		die "no running Docker or Podman found; install one first: https://docs.docker.com/engine/install/"

	bundle=
	case $0 in
	*install.sh) bundle=$(cd "$(dirname "$0")" && pwd) ;;
	esac
	if [ -z "$bundle" ] || [ ! -f "$bundle/VERSION" ]; then
		RELEASES=${EIGENPOST_RELEASES:-https://github.com/eigenpost/eigenpost/releases/latest/download}
		mkdir -p /usr/local/lib/eigenpost
		work=$(mktemp -d /usr/local/lib/eigenpost/download.XXXXXX)
		trap 'rm -rf "$work"' EXIT
		trap 'exit 130' INT TERM
		download release.json "$work/release.json"
		download eigenpost-server.tar.gz "$work/eigenpost-server.tar.gz"
		sum=$(sed -n 's/^ *"sha256": *"\([0-9a-f]\{64\}\)".*/\1/p' "$work/release.json")
		[ -n "$sum" ] || die "the release names no checksum"
		printf '%s  %s\n' "$sum" "$work/eigenpost-server.tar.gz" | sha256sum -c - >/dev/null 2>&1 ||
			die "the download doesn't match its checksum; try again"
		tar -C "$work" -xzf "$work/eigenpost-server.tar.gz"
		bundle=$work/eigenpost-server
	fi

	# Piped into sh, the script itself is on the standard input; what the options leave open is asked on the
	# terminal.
	if [ ! -t 0 ] && (: </dev/tty) 2>/dev/null; then
		"$bundle/bin/eigenpost-$arch" install "$@" </dev/tty
	else
		"$bundle/bin/eigenpost-$arch" install "$@"
	fi
}
main "$@"
