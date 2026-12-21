GO_CACHES = docker volume create eigenpost-go-mod >/dev/null && docker volume create eigenpost-go-build >/dev/null

.PHONY: hooks up down db-down local-up local-dns local-down local-reset local-caldav-check logs seed new-mail \
        mox-image test test-backend test-frontend test-integration test-image test-install test-providers check-refs check-boundaries scan-history keys-init keys-add keys-rotate keys-retire lint lint-backend lint-frontend \
        walk-setup walk-setup-down invite invites invite-resend invite-cancel setup-stalwart

DB       = docker compose -f database/compose.yaml
MAIL     = docker compose -f mail/compose.yaml
BACKEND  = docker compose -f backend/compose.yaml
FRONTEND = docker compose -f webmail/compose.yaml
TESTS    = docker compose -f backend/compose.test.yaml

# Runs both test suites before a push that brings new code (.githooks/pre-push). Once per clone.
hooks:
	git config core.hooksPath .githooks

# --- Dev stacks, one compose project each, on the shared `eigenpost` network ---
# http://localhost:8080, the admin app at http://admin.localhost:8080; Greenmail test/testpass on :3143.

# The folders the stacks mount from .dev, made as you first: a folder Docker makes for a mount is root's,
# and the scripts that write there later can't.
up:
	mkdir -p .dev/keys .dev/admin-keys .dev/stalwart .dev/mox-ca .dev/local/ca
	$(GO_CACHES)
	$(DB) up --detach --wait
	$(MAIL) up --detach --wait
	$(MAIL) run --rm --build seed
	$(BACKEND) run --rm migrate
	$(BACKEND) up --detach --build --remove-orphans
	$(FRONTEND) up --detach

# A fresh, never-set-up Eigenpost for walking first-run setup at http://admin.walk.localhost:8081, on its own empty
# database; needs `make up`. Prints the setup link, code included, once it's ready. Run again to start over. Like an
# install, the dev mox gets a site for the webmail and one for the admin app (webmail. and
# admin.walk.localhost, forwarding to the walk), which the admin app's further addresses are copied from, and the mail domain walk.example.org;
# walk-setup-down removes them all (backend/walk-mox.sh).
WALK_MOX = $(MAIL) exec -T mox sh -s

walk-setup: walk-setup-down
	$(DB) exec -T postgres psql -U eigenpost -d eigenpost -qc 'CREATE DATABASE eigenpost_walk'
	$(WALK_MOX) add <backend/walk-mox.sh
	docker compose -f backend/compose.walk.yaml up --detach
	@echo "Waiting for the setup code…"
	@until docker compose -f backend/compose.walk.yaml exec -T walk-setup test -s /data/setup-code 2>/dev/null; do sleep 2; done
	@printf 'Set up: http://admin.walk.localhost:8081/setup?code=%s\n' "$$(docker compose -f backend/compose.walk.yaml exec -T walk-setup cat /data/setup-code)"

walk-setup-down:
	docker compose -f backend/compose.walk.yaml down --remove-orphans --volumes
	$(WALK_MOX) remove <backend/walk-mox.sh
	$(DB) exec -T postgres psql -U eigenpost -d eigenpost -qc 'DROP DATABASE IF EXISTS eigenpost_walk'

# Leaves the database running (its data persists either way); `make db-down` stops it.
down:
	$(FRONTEND) down
	$(BACKEND) down --remove-orphans
	$(MAIL) down --remove-orphans

db-down:
	$(DB) down

# A pretend internet beside the dev stack (local/compose.yaml): mox in real mode at mail.example.test,
# its DNS and a test CA, so the dashboard's domain checks pass. Needs `make up`; points the dev services at
# that mox until local-down (or the next `make up`). local-dns writes the zones again after a domain is
# added or a key rotated; local-reset also forgets mox's mail and configuration. local-caldav-check runs
# an independent CalDAV client against its calendars.
local-up local-dns local-down local-reset local-caldav-check:
	local/local.sh $(subst local-,,$@)

# make logs STACK=webmail (the page servers; default: auth, the webmail and the admin app)
logs:
	docker compose -f $(or $(STACK),backend)/compose.yaml logs --follow --tail 100

# Sample folders and mail in Greenmail; FORCE=1 adds messages to non-empty folders,
# ONLY=022 appends just that spec's messages. ACCOUNT=alice seeds the dev Stalwart's
# alice@example.org instead (mail/compose.yaml), which keeps mail in memory: reseed after
# every restart.
SEED_ALICE = -e EIGENPOST_SEED_IMAP_HOST=stalwart -e EIGENPOST_SEED_IMAP_PORT=143 -e EIGENPOST_SEED_IMAP_USER=alice \
	-e EIGENPOST_SEED_IMAP_PASS=Alice-dev-pass-1 -e EIGENPOST_SEED_ADDRESS=alice@example.org
seed:
	$(GO_CACHES)
	$(MAIL) run --rm $(if $(filter alice,$(ACCOUNT)),$(SEED_ALICE)) seed go run ./backend/cmd/seed $(if $(FORCE),-force) $(if $(ONLY),-only=$(ONLY)) $(if $(NEW),-new)

# Delivers one new message to INBOX, to try new-mail notifications and live counts.
# ACCOUNT=alice delivers to the dev Stalwart instead.
new-mail:
	$(MAKE) seed ONLY=023 NEW=1

# PROD=1 runs the commands below against production (compose.prod.yaml).

ifeq ($(PROD),1)
PROD_COMPOSE = docker compose -f compose.prod.yaml --env-file .env.prod
INVITE_CMD = $(PROD_COMPOSE) run --rm invite
KEYS_CMD   = $(PROD_COMPOSE) run --rm keys
KEYSET     = /etc/eigenpost-keys/keyset.json
else
INVITE_CMD = $(BACKEND) exec -T admin-api go run ./admin/server/cmd/admin-api
KEYS_CMD   = $(BACKEND) exec -T admin-api go run ./admin/server/cmd/admin-api keys
KEYSET     = /run/eigenpost-keys/keyset.json
endif

need = $(if $($(1)),,$(error $(1) is required, e.g. $(1)=$(2)))

# --- Stalwart: prepares a server for Eigenpost's own mail and invitations (scripts/setup-stalwart.sh) ---
# make setup-stalwart DOMAIN=example.org URL=https://mail.example.org/jmap/ ADMIN=admin@example.org

ENV_FILE ?= .env.prod

setup-stalwart:
	$(call need,DOMAIN,example.org)
	$(call need,URL,https://mail.example.org/jmap/)
	$(call need,ADMIN,admin@example.org)
	scripts/setup-stalwart.sh --domain '$(DOMAIN)' --url '$(URL)' --admin '$(ADMIN)' --env-file '$(ENV_FILE)' $(if $(ALLOW_IP),--allow-ip '$(ALLOW_IP)')

# --- Invitations: a new mailbox, for any domain the operator allows. PROD=1 for production ---
# make invite ADDRESS=info@example.org EMAIL=client@example.net
# make invites    make invite-resend ID=...    make invite-cancel ID=...

invite:
	$(call need,ADDRESS,info@example.org)
	$(call need,EMAIL,client@example.net)
	$(INVITE_CMD) invite '$(ADDRESS)' '$(EMAIL)'

invites:
	$(INVITE_CMD) invites

invite-resend invite-cancel:
	$(call need,ID,the id from make invites)
	$(INVITE_CMD) $@ '$(ID)'

# --- Keys that seal stored passwords (docs/hosting/keys.md). PROD=1 for production ---
# make keys-init    make keys-add    make keys-rotate    make keys-retire ID=...

keys-init:
	$(KEYS_CMD) init --out $(KEYSET)

keys-add keys-rotate:
	$(KEYS_CMD) $(subst keys-,,$@)

keys-retire:
	$(call need,ID,the old key's id from make keys-init or keys-add)
	$(KEYS_CMD) retire '$(ID)'

# --- Tests ---

# Comments and test titles cite no spec, task or requirement numbers.
check-refs:
	scripts/check-spec-refs.sh

# Auth, the webmail, the admin app and setup never import each other; all may import core/ (scripts/check-boundaries.sh).
check-boundaries:
	scripts/check-boundaries.sh

# Every commit on every branch: addresses outside the example domains and the private patterns in
# .dev/history-scan-patterns (gitignored).
scan-history:
	scripts/scan-history.sh

test: test-backend test-frontend

test-backend:
	go run ./backend/cmd/i18ncheck
	go test -race ./...

# timeout: a test stuck in a synchronous render loop blocks vitest's own timeout.
test-frontend:
	cd webmail && node scripts/i18n-check.ts --complete
	cd webmail && timeout 600 pnpm exec vitest run
	cd admin && timeout 600 pnpm exec vitest run
	cd installer && timeout 600 pnpm exec vitest run

# Runs in backend/compose.test.yaml's own network and always tears it down. CI passes TEST_BUILD= after
# loading the Dovecot image it keeps.
TEST_BUILD ?= --build
test-integration:
	$(GO_CACHES)
	$(TESTS) run --rm $(TEST_BUILD) tests; status=$$?; $(TESTS) down --remove-orphans; exit $$status

# The dev and test stacks' mox (EIGENPOST_MOX_IMAGE, default eigenpost-mox:sieve), built from a checkout of
# Eigenpost's mox fork until its published image is pinned.
MOX_SRC ?= ../mox
mox-image:
	docker build -t eigenpost-mox:sieve $(MOX_SRC)

# Builds the four production images and starts them as the stack does, on an empty Postgres.
test-image:
	docker build -f docker/Dockerfile --build-arg SERVICE=auth -t eigenpost-auth:check .
	docker build -f docker/Dockerfile --build-arg SERVICE=webmail -t eigenpost-webmail:check .
	docker build -f docker/Dockerfile --build-arg SERVICE=admin -t eigenpost-admin:check .
	docker build -f docker/Dockerfile --build-arg SERVICE=installer -t eigenpost-installer:check .
	docker/image-smoke.sh eigenpost-auth:check eigenpost-webmail:check eigenpost-admin:check eigenpost-installer:check

# The install end to end, on a simulated internet, with the four images `make -C installer images` builds
# (installer/test/run.sh).
test-install:
	installer/test/run.sh

# Real providers (backend/.env.providers, from providers.env.example). Sends and deletes real mail.
test-providers:
	@[ -f backend/.env.providers ] || { echo "missing backend/.env.providers (copy backend/providers.env.example)"; exit 1; }
	set -a && . backend/.env.providers && set +a && go test -tags provider -count=1 -v ./webmail/server/providertest/ $(if $(RUN),-run 'TestProviders/$(RUN)')

lint: lint-backend lint-frontend

lint-backend:
	go vet ./...
	scripts/check-boundaries.sh

lint-frontend:
	pnpm --filter webmail lint && pnpm --filter admin lint && pnpm --filter installer lint
