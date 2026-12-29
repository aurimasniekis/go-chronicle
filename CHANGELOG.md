# Changelog

All notable changes to Chronicle are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/),
and versions follow [Semantic Versioning](https://semver.org/). Release notes for tagged versions are also
generated from Conventional Commits by the release workflow.

## [Unreleased]

## [0.4.0] - 2026-12-29

### Before you update

- The database is not changed: no migration runs at start, and going back to 0.3.0 needs no restore.
- People with the viewer role see proposals about repeating events (a series, or an occurrence of one) that were made
  before the update as `Busy`, as they see proposals about private events.
- Custom API tokens without `events:private` see proposals about private events and about repeating events made before
  the update as `Busy`, and cannot approve, edit and approve, or retry them (`403`). Without `publishing:manage` they
  see a webhook's `url` as scheme and host only, and importing a webhook needs `publishing:manage`.

### Changed

- Audit entries name a webhook's scheme and host, and a CalDAV account by its user name and the server's host.
- The error of a failed webhook delivery names the address by its scheme and host.
- Without `publishing:manage` (only custom API tokens can read webhooks without it), the API and TerraLink give a
  webhook's `url` as scheme and host. TerraLink's refresh keeps the address Terraform holds while it is the stored one,
  and importing a webhook needs `publishing:manage`.
- Without `events:private` (only custom API tokens can review or read the audit log without it), a proposal about a
  private event reads as `Busy` and can be rejected or withdrawn, but not approved, edited and approved, or retried
  (`403`). This holds when the event, the series of an occurrence or, for a change of a series, one of its changed
  occurrences is private, and for every proposal about a series or an occurrence that was made before the update.
  `GET /audit-events` names the entries about such proposals, and about proposals that no longer exist, `Busy`.
- The reason given when a change waits because it would show an MCP client more of what it sees only as busy time is
  worded more precisely.
- For a move to another calendar Chronicle asks for nobody to be notified, whatever `send_updates` says. `send_updates`
  has no effect on a move, so it no longer needs `allow_invitations`; the answer to the client says so and the proposal
  shows `none`. For a CalDAV original the server is also asked to send no reply to the organizer (`Schedule-Reply: F`).
  A CalDAV server that sends messages itself may still do so.
- Webhooks, Pulse and the summaries of the publishing screen show a private event as busy time at every stage of a
  proposal. An update of an event that was private carries no field-by-field values.

### Fixed

- Events whose CalDAV file name contains `%`, `#` or `?` can be changed.
- A `delete_event` or `move_event` sent again with its `idempotency_key` returns the first proposal also when the event
  is gone, as it is once the change is applied. The client must still be able to read the calendar, for a move both
  calendars.
- An update of one occurrence that Chronicle reads at Google before the first write ends `stale` when its
  visibility is not what the change was planned from.
- A changed occurrence named by its own event ID is not listed as a conflict with itself: `ignore` of `check_conflicts`
  accepts that event ID.

## [0.3.0] - 2026-12-28

### Before you update

- Keep your own backup (`chronicle backup`). The database is upgraded at start (migrations 9 and 10), and v0.2.1 and
  earlier cannot open it afterwards: to go back, restore a copy made before the update (docs/installation.md).
- The upgrade revokes the API tokens of disabled accounts and drops the deliveries queued for webhooks that are off.
  Disabling or deleting an account ends its API tokens for good.
- The upgrade does not turn off the MCP clients and webhooks of accounts that are already disabled. Check them and turn
  off what should not run.
- An event belongs to the MCP client that created it through Chronicle. Existing events take their creator from
  Chronicle's records; where those do not prove it, the event belongs to no client, and `own_events_only` refuses to
  change it.
- A change that is waiting for approval or for the provider may end `stale`; propose it again.
- Some moves and time changes of a series are refused (see "Calendar changes").
- A change that would show an MCP client more of an event waits for a person, also under `auto_approve`.
- Sessions stay signed in, and URLs and MCP client tokens do not change.

### Added

- MCP clients and webhooks show who created them, in the web app and as `created_by` and `created_by_name` in the
  API. An API token creates for its owner. Existing ones take their creator from the audit log; where it does not tell,
  the creator is unknown and they keep running.
- A person can withdraw an approved change that is waiting, in Approvals or through the API.

### Changed

#### Accounts, sessions and tokens

- Disabling or deleting an account, or an administrator resetting its password or two-factor, revokes its API tokens.
  People who change their own password keep their tokens.
- Disabling or deleting an account turns off the MCP clients and webhooks it created. They stay off when the account is
  enabled again, until someone turns them on. The web app lists them before you confirm. For the ones Terraform manages,
  the next `apply` turns them on again unless they have `enabled = false`.
- An administrator's two-factor reset signs the user out everywhere.
- A change made in the web app, through the API, with Terraform or by an MCP client is stored only if the caller still
  has the access for it at the moment of saving. Otherwise it is refused, nothing is stored or sent out, and the audit
  log records `change.refused`. When the calendar's policy then asks for approval, an MCP client's change waits for it.
- A change that only the policy approved is checked again right before it is written; if it is no longer allowed, it
  ends `withdrawn`, or `failed` after an earlier attempt. A change a person approved, or retried, is written.
- The live update stream and MCP listen requests follow the caller's access and end with the session or token, at once
  or within 30 seconds. Clients reconnect and resume where they were.
- A password sign-in that overlaps a password reset or a disable is refused. Linking a single sign-on identity needs
  the second factor when two-factor is on; a link that cannot start answers 429 or 503 with a problem document.
- A request whose session is renewed while it runs is refused and can be sent again. A Google connection that is
  refused, or whose browser is signed out, returns to the calendars page and says why.

#### MCP clients and approvals

- A change that would let a client see more of an event (making a private event it sees as busy time no longer
  private, or moving an event to a calendar that hides fewer fields) waits for a person. The approval page says why.
- `search_events` matches only what the client sees.
- The `proposal.failed` and `proposal.withdrawn` events are also sent for changes that are withdrawn or stopped.
- What a client is told about a change says nothing about fields hidden from it or about a private event; reviewers
  read the whole reason. Without `events:private`, the answers to decisions, proposal history, errors and searches
  treat private events as reading a proposal does.
- A response changes only your own participation; `this_and_future` is refused for responses.

#### Calendar changes

- Refused before anything is written: moving an event that is stored with changed occurrences; moving to Google a
  cancelled event or one with a video-call link; an update of an entire series that would move or remove the original
  start of a changed or cancelled occurrence.
- When the provider's answer is lost or an error, Chronicle looks at what the provider holds. A change is `applied`
  only when it is there, and written again only when there is no trace of it. When it cannot tell for an hour, the
  change ends `failed` and says what may be in the calendar; it can be retried.
- A move that leaves the event in both calendars, or a series update that leaves only one of its two steps made, says
  so. A retry creates what is missing, once. Series ended by such an update carry a mark that calendar apps do not show.
- A change waits while another change of the same event is being applied, then is checked against what is stored.
- At Google, one occurrence is changed only if it is still as it was read. A guest list that touches one of several
  guests sharing an address is refused; other guest details that an update leaves out are kept.

#### Web app, Terraform and operation

- Forms and approval decisions apply to the version on your screen; unsaved choices are kept, and Approvals keeps the
  proposal you are reading selected.
- A Terraform change of an MCP client, a webhook or a CalDAV account with its secret is stored as a whole or not at
  all. A Terraform update that issues a token revokes the other tokens marked as Terraform's for that client; tokens
  issued in the web app stay.
- Turning a webhook off or on drops the deliveries still queued for it.
- A change and its audit entry are stored together.

### Fixed

- `chronicle backup` accepts a relative data directory or `-dir` and paths with spaces or special characters. Of two
  backups started in the same second into one directory, one fails and the other's copy stays.
- Answering an invitation keeps the series' times, title and other guests, and on CalDAV answers only the occurrence
  you chose. A series update starts from the series' own fields, also when it names a changed occurrence.
- A cancelled occurrence that Google lists without the series' UID belongs to its series; occurrences stored apart from
  it join it at the next full synchronization.
- A delete answered with "not found" removes the event only when it is known to be gone.
- A Google calendar with the role `writerWithoutPrivateAccess` counts as readable.
- Line endings in titles, descriptions and locations are compared as equal and written to CalDAV as line breaks.

## [0.2.1] - 2026-12-26

### Changed

- On desktop the sidebar and page headers are roomier, and the Calendars and MCP & Events pages show their section's
  icon beside the title. Where space is short, long names and addresses in tables are cut off, and the Users, API
  Tokens, Audit Logs and Webhooks tables show their less important columns only in wider windows.
- The user dialog shows the sign-in method, two-factor state and creation date. Where API Tokens has no room for the
  "Last used" column, the value stands beside the token hint (not on phones), and from tablet width up a long token
  name wraps instead of being cut off. From tablet width up, a conflicting event's title on Approvals wraps.

## [0.2.0] - 2026-12-18

### Added

- Several Google OAuth clients, for example one per Google Cloud project, such as a work organization's. The client
  named `default` is the one in Settings → Google (or `google.client_id`), as before. Extra clients come from the
  `google.clients` list in the configuration file (YAML only; each secret as a `file:` or `env:` reference, never the
  value) or are added in Settings → Google, where the secret is stored sealed and never returned. `default` is a
  reserved name.
- Connecting through a chosen client: the connect menu offers one item per usable client, and an account card names
  its client, only when there are two or more. `POST /api/v1/accounts/google/start` takes an optional
  `{"client": "<name>"}`; `GET /api/v1/accounts/google/clients` lists the choices for `accounts:manage`;
  `/api/v1/settings/google/clients` lists, reads, creates, replaces (with `If-Match`) and removes stored clients. Each
  account records its client (`google_client` in account responses).
- One account per Google address: connecting an address through another client moves the existing account to it and
  revokes the old refresh token at Google.
- A stored client cannot be removed, lose its secret or change its client ID while accounts use it (409). A client
  from the configuration file is managed there: changing or removing it is refused (422). Accounts whose client is
  taken out of the file need a new sign-in, and startup warns about them.
- The default Google client follows the same rules: its stored secret cannot be cleared while accounts use it (409; in
  TerraLink, a `google` section without `secret_wo`, or destroying it), and a default client stored in the database
  cannot take the client ID of a configuration client (422). Startup warns about such a clash.
- Push notifications record the Google client of each watch channel. When an account moves to another client, its
  channel is reopened with the new client, and Chronicle attempts to stop the old one with the new client's
  credentials. Google may refuse that; the old channel then lingers until it expires (at most 7 days), and its
  notifications are ignored.
- TerraLink: the `tl_chronicle_google_client` resource (write-only `secret_wo`, never in state; import by name;
  `default` and configuration clients are refused) and a computed `google_client` on `tl_chronicle_account` and the
  `tl_chronicle_accounts` data source. The Link's contract is 1.1.0.

### Changed

- `PUT /api/v1/settings/google` now refuses (422) a client ID that another Google client already uses: one Google client
  has one name.
- Startup logs warnings when two Google clients share a client ID, and when a `google.clients` entry hides a stored
  client of the same name (the file wins).
- Push notifications skip an account whose Google client is no longer configured, until the account is connected again.

### Upgrade and rollback

- Migration 0008 runs at start. It adds the `google_clients` table and `google_client` columns; every existing Google
  account is bound to `default`, so nothing changes until another client is added. A snapshot is written to
  `snapshots/` before it runs, as for every migration.
- **Rolling back is not a downgrade.** Starting an earlier build does not undo migration 0008: v0.1.1 and earlier
  refuse to start on the migrated database. To roll back, stop the server and restore the snapshot taken before the
  upgrade (in `snapshots/` next to the database), or a backup taken before upgrading (see
  [backup](docs/backup.md#restoring)). Changes made after that copy are lost. Only the three most recent snapshots
  are kept, so keep a backup of your own before upgrading.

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

[Unreleased]: https://github.com/aurimasniekis/go-chronicle/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/aurimasniekis/go-chronicle/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/aurimasniekis/go-chronicle/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/aurimasniekis/go-chronicle/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/aurimasniekis/go-chronicle/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/aurimasniekis/go-chronicle/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/aurimasniekis/go-chronicle/releases/tag/v0.1.0
