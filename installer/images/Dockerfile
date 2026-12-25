# The images engine.sh runs beside Eigenpost's own, one FROM line per image, named by its AS. Nothing builds
# this file: engine.sh and test/run.sh read the FROM lines, and it is a Dockerfile so that Dependabot finds
# the pins and opens a pull request when a newer image is published, which the install's test then runs.
#
# mox is Eigenpost's build of v0.0.18, with Sieve, ManageSieve, calendars, contacts and the identity
# service, which also sends the server's own mail in each brand's look; a
# mox that offers ManageSieve gets it enabled, and the webmail's filters and auto-reply with it, and one
# that offers the identity service signs the webmail's people in with tokens. They go together: this
# Eigenpost is made for this mox.
FROM ghcr.io/eigenpost/mox:v0.0.18.2 AS mox
# Only minor versions move: a new major version of Postgres can't open the data of the old one.
FROM postgres:16.16-alpine AS postgres
# mox's DNS resolver: Alpine's own unbound image, which publishes only latest, so pinned by digest.
FROM alpinelinux/unbound:latest@sha256:ed48b281389f46e909104dd3f2622d26b9a91131203d94a9b3c50b40b404373d AS resolver
# HTTPS for an install without a mail server; with one, mox does it.
FROM caddy:2.11.9-alpine AS proxy
