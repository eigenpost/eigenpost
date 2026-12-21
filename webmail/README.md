# The webmail

The app people read their mail in: a React app here, built with Vite, and its Go service in `server/`
(`server/cmd/webmail-api` starts it). They share only the REST API described in [docs/api/](../docs/api/README.md).

- **Run it:** `make up` in the repository's root ([Contributing](../CONTRIBUTING.md#running-it)).
- **How it works:** the [architecture notes](../docs/architecture.md), one section per area.
- **How it looks:** [DESIGN.md](DESIGN.md).
- **What it shares with the admin app** (components, API client, translations, sign-in) is in `core/packages/`.
