# The images install.sh runs, one FROM line per image, named by its AS. Nothing builds this file:
# install.sh and test/run.sh read the FROM lines, and it is a Dockerfile so that Dependabot finds the
# pins and opens a pull request when a newer image is published, which the end-to-end test then runs.
#
# mox is Eigenpost's build of v0.0.15, with Sieve, ManageSieve, calendars, contacts and the identity
# service, which also sends the server's own mail in each brand's look; a
# mox that offers ManageSieve gets it enabled, and the webmail's filters and auto-reply with it, and one
# that offers the identity service signs the webmail's people in with tokens. They go together: this
# Eigenpost is made for this mox.
FROM ghcr.io/eigenpost/mox:v0.0.15.11 AS mox
# Eigenpost's three services, always at one version.
FROM ghcr.io/eigenpost/auth:1.0.0 AS auth
FROM ghcr.io/eigenpost/webmail:1.0.0 AS webmail
FROM ghcr.io/eigenpost/admin:1.0.0 AS admin
# Only minor versions move: a new major version of Postgres can't open the data of the old one.
FROM postgres:16.15-alpine AS postgres
# mox's DNS resolver: Alpine's own unbound image, which publishes only latest, so pinned by digest.
FROM alpinelinux/unbound:latest@sha256:6145b05bc4a60d53d9b015656bf354b2714bc3919a3378e096255d80fd64d2ba AS resolver
# HTTPS for an install without a mail server; with one, mox does it.
FROM caddy:2.10.2-alpine AS proxy
