# Changelog

All notable changes to Chronicle are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/),
and versions follow [Semantic Versioning](https://semver.org/). Release notes for tagged versions are also
generated from Conventional Commits by the release workflow.

## [Unreleased]

### Added

- Web: several Google clients. The connect menu offers one item per usable client (unchanged with only the default
  one), an account card names its client when there are two or more, and Settings → Google lists the clients with
  their source, adds, edits and removes stored ones, and disables removal while accounts use a client.
- Push notifications with several Google clients: a watch channel records the client it was opened with; when an
  account moves to another client the channel is reopened with it and the old one stopped, and an account whose
  client is missing is skipped. Terraform's `tl_chronicle_account.google_client` keeps its prior value, and the
  Google client resource is part of the conformance run.
- Groundwork for several Google OAuth clients (such as a personal and a work Cloud project): migration 0008 records
  the client that authorized each Google account (`google_client` in account responses), and tokens are refreshed
  with that client. Existing Google accounts belong to the client named `default`, the one in Settings → Google;
  it is still the only client, so nothing changes yet. Rolling back to an earlier release after this migration
  needs the snapshot taken before the upgrade (in the data directory's `snapshots/`) or a backup taken before
  upgrading: v0.1.1 and earlier refuse to start on this schema.
- More Google OAuth clients in the configuration: a `google.clients` YAML list (`name`, `label`, `client_id`,
  `client_secret` as a `file:<path>` or `env:<NAME>` reference; YAML only). The settings layer gains the client
  registry: clients from the configuration (managed: changing or deleting one is refused with 422), clients stored in
  the database (secret sealed per client name, never returned; the client ID cannot change and the client cannot be
  deleted while accounts use it, 409) and the reserved name `default`. The configuration wins over a stored client of
  the same name. Nothing in the web app or API offers a second client yet.
- Connecting Google accounts through a chosen OAuth client: `POST /accounts/google/start` takes an optional
  `{"client": "<name>"}` (default: `default`), and the callback exchanges the code with the client recorded when the
  sign-in started. `GET /accounts/google/clients` lists the clients to connect with (name, label, ready; for
  `accounts:manage`), and `/settings/google/clients[/{name}]` lists, reads, creates, replaces (If-Match) and removes
  stored clients. One account per Google address: signing in through another client moves the account to it and
  revokes the old client's token. Removing a client in use, removing its secret or changing its client ID is refused
  with 409; accounts of a client dropped from the configuration need a new sign-in, with the reason, and startup
  warns about them and about two clients sharing a client ID. `/settings/google` refuses the client ID of another
  client, and client label limits count characters rather than bytes.
- TerraLink: the resource `tl_chronicle_google_client` (name, label, client ID, `secret_wo`; import by name; the
  secret never reaches state; `default` and configuration clients are refused) and a computed `google_client` on
  `tl_chronicle_account` and the `tl_chronicle_accounts` data source. The Link's contract is 1.1.0.

### Fixed

- `PUT /settings/google/clients/{name}` with `If-Match` on a client that does not exist answers 412 instead of
  creating it, and the audit entry of a new client's secret says `set`.

## [0.1.1] - 2026-12-18

### Fixed

- `chronicle_build_info` reported `version="dev"` and `revision="unknown"` in released images: the gauge read the
  toolchain's build information instead of the version and commit stamped into the binary. It now matches
  `chronicle version`. CI builds the image with `VERSION`, `COMMIT` and `DATE` and asserts both.

## [0.1.0] - 2026-12-17

### Added

- `chronicle version` reports the commit and date as well as the version, for binaries from `make build`, the
  container image (`COMMIT` and `DATE` build args) and release builds.
- Calendar aggregation from Google (OAuth, incremental sync, push notifications) and CalDAV (`sync-collection`,
  server time zones), with recurring series expanded into occurrences.
- MCP server and agent API (`/mcp`, `/agent/v1`) with per-account and per-calendar policies, restrictions and grants,
  an approval queue for proposed changes, and per-client tokens and rate limits.
- Publishing of calendar and proposal events to Pulse (NATS) and webhooks.
- Web interface (React), administration API with RBAC, audit log, retention, metrics and health checks.
- Google OAuth client and Pulse connection from configuration (`CHRONICLE_GOOGLE_CLIENT_ID`,
  `CHRONICLE_GOOGLE_CLIENT_SECRET[_FILE]`, `CHRONICLE_PULSE_URL`, `CHRONICLE_PULSE_CREDENTIALS[_FILE]`,
  `CHRONICLE_PULSE_CA_FILE`, `CHRONICLE_PULSE_PREFIX`), overriding and locking the stored settings; TerraLink reads the
  effective values.
- Settings → Authentication lists linked single sign-on identities with an unlink action (after a recent sign-in) and a
  "Link Porch" button; a link that fails comes back to that page with the reason instead of the sign-in page.
- Single sign-on through one OpenID Connect provider (such as Porch) from `auth.oidc` (`CHRONICLE_AUTH_OIDC_ISSUER`,
  `CHRONICLE_AUTH_OIDC_CLIENT_ID`, `CHRONICLE_AUTH_OIDC_CLIENT_SECRET[_FILE]`, `CHRONICLE_AUTH_OIDC_LABEL`,
  `CHRONICLE_AUTH_OIDC_PROVISIONING` and more): callback `/api/v1/auth/sso/porch/callback`, linked identities only by
  default or just-in-time accounts (`jit`) with a role and e-mail domain or group rules, an optional local second
  factor, and the link, list and unlink API in `api/openapi.yaml`; validated at startup (https issuer and
  `http.external_url` required) and audited.
- Terraform support through TerraLink (`tl_chronicle_*` resources and data sources).
- Documentation site (VitePress).
- `chronicle backup` writes a consistent, timestamped copy of the database while the server runs and prunes old copies.
- `http.management_listen` (`CHRONICLE_HTTP_MANAGEMENT_LISTEN`): a second listener serving `/metrics` without
  authentication, `/healthz` and `/readyz`; `chronicle healthcheck` uses it when set. New gauge
  `chronicle_pulse_outbox_pending`.

### Fixed

- Container image: `/data` exists in the image and is owned by the non-root user, so a fresh named volume lets the
  server start (it failed with `permission denied` on `/data/chronicle.db`). CI now smoke-tests the image with a fresh
  volume, a read-only root filesystem and dropped capabilities, and checks `/readyz`.

[Unreleased]: https://github.com/aurimasniekis/go-chronicle/compare/v0.1.1...HEAD
[0.1.1]: https://github.com/aurimasniekis/go-chronicle/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/aurimasniekis/go-chronicle/releases/tag/v0.1.0
