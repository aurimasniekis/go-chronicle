# Changelog

All notable changes to Chronicle are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/),
and versions follow [Semantic Versioning](https://semver.org/). Release notes for tagged versions are also
generated from Conventional Commits by the release workflow.

## [Unreleased]

### Added

- MCP clients and webhooks show who created them, in the web app and as `created_by` and `created_by_name` in the API.
  An API token creates for its owner. Existing ones take their creator from the audit log; where it does not tell, the
  creator is unknown and they keep running. The database migration also revokes the API tokens of disabled accounts and
  drops the deliveries queued for webhooks that are off. It means v0.2.1 and earlier cannot open the upgraded
  database; to roll back, restore the copy made before the upgrade (docs/installation.md).

### Changed

- `search_events` matches only what the client sees: hidden fields and private events change neither the results,
  their order nor `truncated`.
- A change by an MCP client that would let it see more of an event waits for a person, also under `auto_approve`:
  making a private event it sees as busy time no longer private, and moving an event to a calendar that hides fewer
  fields. The approval page shows why a pending proposal waits (docs/mcp.md).
- Without `events:private`, the answers to approval decisions and a proposal's history treat private events as reading
  a proposal does, recorded errors are withheld, and searches of proposals and occurrences do not match them.
- What an MCP client is told about a change says nothing about the fields hidden from it, or about the details of a
  private event: reasons and warnings about them say only that a person can do it in the calendar app, and its
  proposals leave them out of `changed` and `title`. People who review proposals read the whole reason
  (docs/mcp.md).
- The MCP policy of an account and the calendars of an MCP client are saved against the version you started editing.
  When a newer one arrives, what you chose stays on screen until you reload.
- The calendars form of an MCP client keeps unsaved choices while its sheet is open, and starts anew for another
  client.
- Editing an MCP client token sends only what you changed.
- On Approvals, the proposal shown stays selected when new ones arrive, a decision applies to the proposal and version
  you see, and the page moves on to the next one only if you still look at the decided one.
- Disabling or deleting an account, or resetting its password or two-factor as an administrator, revokes its API tokens
  for good. People who change their own password keep their tokens.
- Disabling or deleting an account turns off the MCP clients and webhooks it created. They stay off when the account is
  enabled again, until someone turns them on. The web app lists them before you confirm.
- Turning a webhook off or on drops the deliveries still queued for it.
- A Terraform create or update stores an MCP client's fields, grants and new token together, and a webhook's fields
  and new secret together. One that is refused or fails changes none of them.
- A Terraform update that issues a token revokes every other token Terraform issued for that MCP client, so one of them
  works, also when the same update arrives more than once. Tokens issued in the web app stay.
- Changing a CalDAV account together with its password stores both at once. A password that does not work, or one sent
  for a Google account, changes nothing.
- The live update stream sends a change only to a caller who may see it at that moment. It ends when the session or API
  token does, or the account is disabled or deleted: at once, or within 30 seconds. An MCP listen request ends in the
  same way with its client or token. Clients reconnect and resume after the last change they received.
- A Google connection that is refused, or whose browser is signed out, returns to the calendars page and says why.
- A request whose session is renewed while it runs is refused with a message that says it can be sent again.
- Every Terraform operation confirms the API token's access, as stored, before it answers.
- A password sign-in that overlaps a password reset or a disable of the account is refused and leaves no session.
- Linking a single sign-on identity needs the second factor when two-factor is on. A link that cannot start (rate
  limited, or the provider unavailable) answers 429 or 503 with a problem document.
- Resetting a user's two-factor as an administrator signs that user out everywhere.
- A change to your own account (password, two-factor, recovery codes, linking or unlinking a single sign-on
  identity) is stored only if, at the moment of saving, the session asking for it is live and the account enabled.
  Otherwise the request is refused and nothing changes.
- A change made by a person or an API token, in the web app, through the API or with Terraform, is stored only if, at
  the moment of saving, the session or token works, the account is enabled and the permission is held. Otherwise the
  request is refused with 401 or 403, nothing is stored or sent out, and the audit log records `change.refused`.
  Creating and revoking your own API tokens needs a live session and an enabled account in the same way.
- A change of an MCP client is stored only if, at the moment of saving, the client is on and not expired, its token
  works, it may use the tool, and its access to every calendar involved allows the change. When that access asks for
  approval, the change waits for it. Otherwise the request is refused, nothing is stored or written to a calendar, and
  the audit log records `change.refused`.
- A change that only the calendar's policy approved is checked again right before it is written: the client and its
  token have to work, the client has to have the tool, and the policy has to approve the change for this client.
  Otherwise it ends as `withdrawn` with the reason, and the audit log records `proposal.withdrawn`; after an earlier
  attempt that may have reached the calendar it ends `failed`, says what may be there and can be retried. A change that
  a person approved, or retried after it failed, is written.
- A change whose outcome at the provider is unknown is written again when the provider has no trace of it, while other
  work on that calendar goes on.
- A move whose copy is deleted at Google before the original is deleted keeps the original.
- When a calendar provider answers a move with an error, Chronicle asks what both calendars hold. A move whose copy is
  there and original gone is `applied`; one that leaves both names the calendars and the extra copy; when the provider
  cannot tell, or a server error leaves open whether the original is still being deleted, the reason says that the event
  may be in both calendars. A half-done move whose original changed, or whose calendar takes no changes, names both
  calendars too. An unfinished move that Chronicle finds with original and copy both gone writes nothing and ends
  `stale`.
- A delete answered with "not found" removes the event only when it is known to be gone: Google has it as cancelled, or
  its calendar can be read without it. While the calendar cannot be read, the delete stays `applying`; an hour after the
  last attempt it ends `failed`, says that the event may still be in the calendar, and can be retried. A delete whose
  answer was lost follows the same rule.
- An update, a response or a delete of occurrences whose answer was lost ends `failed` an hour after the last attempt
  when the provider cannot tell what became of the event.
- An update of this and future occurrences ends as `applied` only when the old series has ended and its new part is
  there. When only the first step was made, Chronicle creates the new part, or ends the change as `failed` and says that
  the series ends early and its new part is missing. A person's retry creates the missing part once.
- A series counts as ended by an update of this and future occurrences only when it carries that change's mark: a private
  extended property at Google, an `X-CHRONICLE-ENDED-BY` property on CalDAV. Calendar apps do not show it. When someone
  else ended the series, at the same or an earlier occurrence, Chronicle creates no new part, also not on a retry: the
  change ends `stale` and says so.
- A change of an event waits while another change of the same event is `applying`, and is then checked against what is
  stored. It stays `approved` with the reason, for an hour at most for each change it waits for. A person's retry, and
  changes of the original or the copy of a move, wait in the same way. A person can withdraw a change that waits; one
  with an earlier attempt ends `failed` with what may be there, and can be retried.
- The reason of a half-made change that can be retried says that a retry creates the missing part, so it must not also
  be created by hand.
- A create in a calendar that no longer exists at the CalDAV server ends `failed` at once.
- A change of one occurrence at Google that was unfinished while Chronicle was upgraded, and that cannot be compared
  with the occurrence, says to propose it again.
- Approvals keeps the buttons off on a proposal whose decision is on the way, also after you leave the page and come
  back.
- The audit log takes from an address only what is named like an action, and shows an actor or target filter only when
  the log has it. The calendars page takes only a calendar ID from an address.
- A Google sign-in whose settings cannot be read no longer says that the Google client is not set up.
- When the new part of a series was created and then deleted at Google, the reason says that a retry cannot create it
  again and what to do instead. A change that fails before anything is sent does not say that the series may end early.
- An update, a response or a delete of occurrences whose answer was lost, or that the provider answered with an error, is
  `applied` only when the event has what the change writes. When someone else changed the event instead, it is `stale`.
- In a move, an event counts as gone only when Google has it as cancelled or its calendar can be read without it. While
  a calendar of an unfinished move cannot be read, the move stays `applying`; an hour after the last attempt it ends
  `failed`, says that the event may be in both calendars, and can be retried.
- An event belongs to the MCP client that created it through Chronicle, whoever changes, divides or moves it later.
  `own_events_only` and `created_by_you` go by that; an occurrence belongs to its series' creator. It is checked when a
  change is stored and, for one that only the policy approved, right before it is written. A database migration takes
  the creator of existing events from Chronicle's records. Where they do not tell, the event belongs to nobody, and
  `own_events_only` refuses to change it (docs/mcp.md).
- A move to another calendar that would lose or double an event is refused before anything is written, and the original
  stays: an event stored with changed occurrences, and to Google a cancelled event, which Google treats as deleted, or an
  event with a video-call link, which Chronicle cannot hand over.
- An update of an entire series that would move or remove the original start of a changed or cancelled occurrence is
  refused, as that date could show twice or come back.
- Deleting an MCP client revokes every token it has at that moment, and a token is issued only for a client that exists
  when the token is stored.
- When reading the roles fails after an account changed, Chronicle tries again until the permissions in use follow the
  stored roles.
- Issuing, renaming, expiring or revoking an MCP client token, and deleting a client, takes effect only together with
  its audit entry; if the entry cannot be written, the request fails and changes nothing.
- A create whose answer was lost is sent again only when its calendar can be read without the event. While it cannot,
  the proposal stays `applying`; an hour after the last attempt it ends `failed` and says that the event may be there.
  A retry uses the same event ID.
- A create that a provider answers with an error is `applied` when the event is there. It ends `failed` or `stale`
  only when the event is not there or the only request was refused; while Chronicle cannot tell, it stays `applying`.
- One occurrence at Google is read before it is changed and written on the condition of its ETag. After a lost answer
  Chronicle asks about that occurrence: a change that was made is not made again, and a newer one is not replaced.
  When Chronicle has no stored version of the occurrence and it differs from what the change was planned from, guests
  who share an address included, the change ends `stale`. While it cannot be read, the change stays `approved` for an hour at most.
- In the `attendees` of an update, what is left out of a guest who stays is kept, `optional` included.
- A guest list that removes, adds or changes one of several guests sharing an address is refused: change those in the
  calendar app. Other changes of the list keep each of them.
- An update is not refused because a guest who is on the event already has an address without `@`.
- Line endings (LF, CRLF, CR) in titles, descriptions and locations are compared as equal and written to CalDAV as line
  breaks.
- A Google calendar with the role `writerWithoutPrivateAccess` counts as readable.
- While the database cannot be read, an unfinished change stays `applying` and is asked about again.

### Fixed

- `chronicle backup` accepts a relative data directory or `-dir`, such as the default `data`, and paths that contain
  spaces, `#` or `%`; `-dir` may also contain `?`. Of two backups started in the same second into one directory, one
  fails instead of replacing the other's copy, and a later backup also deletes the journal of an interrupted one.
- Answering an invitation changes only your participation: with `entire_series` the series keeps its times and title,
  on CalDAV an answer to one occurrence no longer answers the others, and `this_and_future`, which divided the series,
  is refused. Other guests' entries stay as they are, after a response and after an update of the guest list, and a
  response that leaves a guest missing says which event to check. An update of the entire series no longer copies a
  changed occurrence's other fields to it, and neither does the new part of an update of this and future occurrences. A
  waiting update of a series that may hold such a copy ends `stale`: propose it again.
- A cancelled occurrence that Google lists without the series' UID belongs to its series, so its date no longer shows
  as busy, and one deleted through Chronicle stays deleted. Occurrences stored apart from their series join it at the
  next full synchronization.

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

[Unreleased]: https://github.com/aurimasniekis/go-chronicle/compare/v0.2.1...HEAD
[0.2.1]: https://github.com/aurimasniekis/go-chronicle/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/aurimasniekis/go-chronicle/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/aurimasniekis/go-chronicle/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/aurimasniekis/go-chronicle/releases/tag/v0.1.0
