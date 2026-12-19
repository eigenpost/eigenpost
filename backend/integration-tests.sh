#!/bin/sh
# The tests in `//go:build integration` files, and only those: the tag also compiles every untagged
# test, which `make test` and CI's backend job already run. backend/compose.test.yaml runs this from the repository's root.
set -eu
files=$(grep -rl --include='*_test.go' --exclude-dir=node_modules '^//go:build integration' ./core ./auth ./webmail ./admin ./backend)
packages=$(for f in $files; do dirname "$f"; done | sort -u)
names=$(sed -n 's/^func \(Test[A-Za-z0-9_]*\)(.*/\1/p' $files | sort -u | paste -sd'|' -)
exec go test -race -count=1 -tags integration -run "^($names)\$" $packages
