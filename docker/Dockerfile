# The production image of one service: SERVICE=auth, webmail, admin or installer (a new install's setup).
# Each holds its own program and its own pages, nothing of the others', and serves them itself on one port
# (docs/hosting/). Auth has no pages: the webmail and the admin app show its screens and pass on what it is
# asked.
# HTTPS comes from the server's own proxy, or the optional bundled Caddy.
# Build context: the repository root. The database migrations are compiled into every program
# (`/eigenpost migrate`), so these four images are all a release publishes.
# The pages and the Go binary build on the builder's own platform and the binary is cross-compiled,
# so an arm64 image needs no emulation; only the last stage is the target's.
ARG SERVICE
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
ARG SERVICE
WORKDIR /app
RUN corepack enable && corepack prepare pnpm@11.1.2 --activate
# Every package of the workspace, for the lockfile; only the service's are installed.
COPY pnpm-lock.yaml pnpm-workspace.yaml ./
COPY webmail/package.json webmail/
COPY admin/package.json admin/
COPY installer/package.json installer/
COPY core/packages/ui/package.json core/packages/ui/
COPY core/packages/api/package.json core/packages/api/
COPY core/packages/i18n/package.json core/packages/i18n/
COPY core/packages/session/package.json core/packages/session/
RUN pnpm install --frozen-lockfile --filter "$SERVICE..."
COPY core/packages/ core/packages/
# The icon and the theme script, which every app's pages use.
COPY webmail/public/ webmail/public/
COPY $SERVICE/ $SERVICE/
# Same origin as the API: requests go to /api/... on the site itself.
ENV VITE_API_BASE_URL=""
RUN pnpm --filter "$SERVICE" build && mv "$SERVICE/dist" /web
# Gzipped copies next to the text files; the server sends them to clients that take gzip.
RUN find /web -type f \( -name '*.html' -o -name '*.js' -o -name '*.css' -o -name '*.svg' -o -name '*.json' \) \
      -exec sh -c 'gzip -9 -c "$1" > "$1.gz"' _ {} \;

FROM --platform=$BUILDPLATFORM golang:1.27 AS build
ARG SERVICE TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY core/server/ core/server/
COPY $SERVICE/server/ $SERVICE/server/
# The release, for how the service names itself to mail and calendar servers; empty says "dev".
ARG VERSION=
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X github.com/eigenpost/eigenpost/core/server/version.version=$VERSION" -o /out/eigenpost "./$SERVICE/server/cmd/$SERVICE-api"

# Where each service's pages come from: the stages of the others aren't built.
FROM web AS pages-webmail
FROM web AS pages-admin
FROM web AS pages-installer
FROM build AS pages-auth
RUN mkdir /web
FROM pages-$SERVICE AS pages

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/eigenpost /eigenpost
COPY --from=pages /web /web
# Each program reads its own of the two.
ENV EIGENPOST_WEB_DIR=/web EIGENPOST_ADMIN_WEB_DIR=/web
USER nonroot
EXPOSE 8080
ENTRYPOINT ["/eigenpost"]
