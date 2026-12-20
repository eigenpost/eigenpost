# The three Eigenpost images the simulation runs; built from a checkout of eigenpost/webmail.
AUTH_IMAGE ?= eigenpost-auth:dev
WEBMAIL_IMAGE ?= eigenpost-webmail:dev
ADMIN_IMAGE ?= eigenpost-admin:dev
WEBMAIL_SRC ?= ../webmail
# Eigenpost's mox, with Sieve, built from a checkout of the fork until its image is published.
MOX_IMAGE ?= eigenpost-mox:sieve
MOX_SRC ?= ../mox
SHELLCHECK_IMAGE := koalaman/shellcheck:v0.10.0

.PHONY: test test-pinned lint webmail-images mox-image

# The install, end to end, on the simulated internet in test/.
test:
	AUTH_IMAGE=$(AUTH_IMAGE) WEBMAIL_IMAGE=$(WEBMAIL_IMAGE) ADMIN_IMAGE=$(ADMIN_IMAGE) MOX_IMAGE=$(MOX_IMAGE) test/run.sh

# The same with the images images/Dockerfile pins, as published: what operators get, and what CI runs.
test-pinned:
	PINNED=1 test/run.sh

lint:
	docker run --rm -v "$(CURDIR):/mnt:ro" -w /mnt $(SHELLCHECK_IMAGE) -x -s sh install.sh scripts/release-json.sh test/run.sh test/rollback.sh test/front.sh

webmail-images:
	docker build -f $(WEBMAIL_SRC)/docker/Dockerfile --build-arg SERVICE=auth -t $(AUTH_IMAGE) $(WEBMAIL_SRC)
	docker build -f $(WEBMAIL_SRC)/docker/Dockerfile --build-arg SERVICE=webmail -t $(WEBMAIL_IMAGE) $(WEBMAIL_SRC)
	docker build -f $(WEBMAIL_SRC)/docker/Dockerfile --build-arg SERVICE=admin -t $(ADMIN_IMAGE) $(WEBMAIL_SRC)

mox-image:
	docker build -t $(MOX_IMAGE) $(MOX_SRC)
