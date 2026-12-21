# Contributing to Eigenpost

Thanks for wanting to help. This page covers how a change gets in: proposing it, the checks it has to pass,
how commits are written, and the conventions the code keeps.

## Proposing a change

- **Small fixes** (a typo, a clear bug with an obvious fix): open a pull request straight away.
- **Anything larger** (a feature, a change in behaviour, a new API field, a refactor across files): open an
  issue first and describe what you want to change and why. Agreeing on the shape before the code saves
  rewriting it.
- **Security problems** never go in a public issue. See [SECURITY.md](SECURITY.md).

Work ships in releases. Each release has its own branch, `release/X.Y`, cut from `main`; the specs and
fixes it holds go into it by pull request, and it goes into `main` when it ships. Pull requests target the
open release branch, never `main`; a pull request into `main` from any other branch fails its `target`
check.

```sh
git switch release/1.0 && git pull
git switch -c feat/my-change
# ...commit...
git push -u origin feat/my-change
# open a pull request into release/1.0
```

Keep a branch to one change and short-lived. Rebase it on its release branch rather than merging the release
branch into it.

### Branches

| Branch | Purpose | Merges from |
|---|---|---|
| `main` | Released code only. Every commit on `main` is a tagged release. | `release/*`, `hotfix/*` |
| `release/X.Y` | One release: the specs and fixes it ships. Always builds and passes the checks. | `feat/*`, `fix/*`, `docs/*`, `chore/*`, `refactor/*`, `test/*` |
| `feat/<short-name>` | New features. | branched from the release branch |
| `fix/<short-name>` | Bug fixes for unreleased code. | branched from the release branch |
| `hotfix/<short-name>` | Urgent fixes to a released version. | branched from `main`, merged into `main` **and** the open release branch |

## Running it

See [README.md](README.md) for setup. In short, `make up` starts the database, a test mail server, the
services and the page servers with hot reload; open `http://localhost:8080` and sign in as `test@localhost` /
`testpass`. `make seed` fills the test mailbox with folders and sample mail.

The dev mox runs in its local mode, without DNS or certificates, so the admin app's domain checks fail on
it. `make local-up`, after `make up`, adds a pretend internet beside the stack (`local/compose.yaml`): mox
in real mode at `mail.example.test`, a DNS server holding the records mox asks for, and a test certificate
authority. The dev services use that mox until `make local-down` or the next `make up`. `make local-dns`
writes the records again after a domain is added or a key rotated. Every check passes except DNSSEC,
because the zones aren't signed. Mail to real outside domains doesn't leave the machine.

To open it in a browser, point `mail.example.test` and `admin.example.test` at this machine (the hosts
file) and have a local web server forward them to `localhost:8080` with a certificate the browser trusts
(Caddy with an mkcert certificate, say). `admin.localhost:8080` keeps hot reload; over HTTPS the page
loads the current code on each reload.

## Checks

A pull request has to pass the same checks GitHub runs on it:

```sh
make test              # backend tests with the race detector, the frontend tests, translation checks
make test-integration  # backend against real mail and database servers, in containers
make test-image        # the production images build and start: migrate, keys, the services
make test-install      # the install end to end, after `make -C installer images` (installer/docs/testing.md)
make lint              # go vet, the import boundaries and the frontend linter
```

The frontend also has to typecheck: `pnpm --filter webmail exec tsc -b`, and the same for `admin` and
`installer`. Go code is formatted with `gofmt`.

`make hooks` installs a pre-push hook that runs the test suites before a push that brings new code, so a
failure shows up on your machine first. Commits already on GitHub (a release tag, a new branch at a pushed
commit) and Markdown-only changes skip them. The suites are slow; while working, run only the tests you touch
(`go test ./core/server/x -run Name`, `pnpm exec vitest run <file>`) and the full set once before pushing.

## Commits

[Conventional Commits](https://www.conventionalcommits.org/), with a scope:

```
<type>(<scope>): <summary>
```

Types: `feat`, `fix`, `docs`, `test`, `refactor`, `chore`, `perf`, `revert`. Scopes name the area:
`backend`, `frontend`, `api`, `imap`, `smtp`, `sieve`, `auth`, `i18n`, `dev`, and so on.

The summary says what changes; the body, when there is one, says why. Stage only the files that belong to the
change.

## Conventions

- **Services and a core.** Auth (`auth/`), the webmail (`webmail/`), the admin app (`admin/`) and the installer
  (`installer/`) never import each other's code, Go or TypeScript; what they share goes in `core/`. [docs/architecture.md](docs/architecture.md#layout) has
  the layout; `make lint` checks the rule.
- **The API is the contract.** The backend and frontend share no source files. A new endpoint or field is
  described in [docs/api/](docs/api/README.md) first, and a rule both sides need is implemented on each side
  and held to the test vectors written there.
- **Never silence a check.** No `eslint-disable`/`oxlint-disable`, `@ts-ignore`, `@ts-expect-error`,
  `//nolint` or `as any` to get past lint or types. Fix the code, or change the rule once in its config with a
  reason.
- **Errors are handled**: shown, logged or returned, never swallowed by an empty `catch`.
- **Comments explain why**, in plain words. What the code does should be readable from the code.
- **UI copy is minimal**: labels and the errors that matter. No explanatory or reassuring prose.
- **Privacy.** No real addresses, hostnames, mail content or personal names anywhere in the repository: code,
  tests, fixtures or docs. Use `example.com`, `example.org` and `example.net`, the names `alice` and `bob`, and
  the test server's `test@localhost`. Secrets live only in gitignored files (`backend/.env` and the like); only
  the `*.example` files are committed.

[docs/architecture.md](docs/architecture.md) explains how each area works and the traps in it. Read the
section for the area you're changing before you change it.

## Translations

Adding or correcting a language touches only that language's files. See
[docs/translating.md](docs/translating.md).

## Releases

For maintainers.

1. Open a pull request from `release/X.Y` into `main` titled `release: vX.Y.0`. In it, point Dependabot's
   `target-branch` (`.github/dependabot.yml`) at the next release branch, since Dependabot reads its
   settings from `main`.
2. Merge it with a merge commit (not squash), so the release's history stays whole on `main`.
3. Tag the merge commit on `main`: `git tag -a vX.Y.0 -m "vX.Y.0" && git push origin vX.Y.0`, then delete the
   release branch and cut the next one from `main`.
4. The release workflow publishes the images, then the release page with what operators install from:
   `eigenpost-server.tar.gz`, the installer's bundle, and `release.json`, its version, images and checksum and
   from which version it upgrades by itself. Then it rebuilds the site so its docs and
   landing page follow. Without its `SITE_PAGES_TOKEN` secret that last job fails, saying to run
   `gh workflow run pages --repo eigenpost/eigenpost.github.io` by hand.

The release workflow refuses to publish unless the mox the checks ran against (`MOX_REF` in
`.github/workflows/ci.yml`) carries one of the fork's release tags, such as `v0.0.15.4`: Eigenpost is only
released tested against a mox operators can get. Release mox first when Eigenpost needs a new one.

A release reaches people the moment its page is up, since installs take the latest one. The install test must have
passed on the release's last commit, with the upgrade from the previous release (`PREVIOUS`,
[installer/docs/testing.md](installer/docs/testing.md)), and the maintainers' own server runs a build of it first.
Up to 0.19 the installer had a repository and versions of its own, `eigenpost/installer`.

Each release's database migrations must still work with the previous release's code: add a column or table in
one release and remove the old one in a later release, never both at once. Going back a release is then an
image swap, and the database backup the installer takes before an upgrade is only a last resort.

Versions follow [Semantic Versioning](https://semver.org/). Until 1.0.0, a minor version may contain breaking
changes.

Hotfixes branch from `main` as `hotfix/<name>`, go into `main` by pull request as a patch release, and `main`
is then merged into the open release branch. Dependabot's security updates are the one other way into `main`:
GitHub opens them there whatever `dependabot.yml` says, and merging one is a patch release too.
