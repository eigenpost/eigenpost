# Eigenpost's own images the test installs, built from this checkout, and mox's, which images/Dockerfile pins
# unless MOX_IMAGE names another, such as one built here (`make mox-image` at the root).
SHELLCHECK_IMAGE := koalaman/shellcheck:v0.10.0

.PHONY: test lint images

# The install, end to end, on the simulated internet in test/.
test:
	test/run.sh

lint:
	docker run --rm -v "$(CURDIR):/mnt:ro" -w /mnt $(SHELLCHECK_IMAGE) -x -s sh install.sh engine.sh scripts/bundle.sh scripts/release-json.sh test/run.sh test/rollback.sh test/front.sh

images:
	for service in auth webmail admin installer; do \
		docker build -f ../docker/Dockerfile --build-arg SERVICE=$$service -t eigenpost-$$service:dev .. || exit 1; \
	done
