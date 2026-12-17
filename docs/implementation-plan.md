# Implementation status

What exists in the code today and what remains, by area. "Done" means
implemented and, where noted, tested; it does not mean released (there is no
tagged release yet). Known defects are listed at the end.

## Summary

| Area | Status |
| --- | --- |
| Server, configuration, storage | Done |
| People, roles, sessions, API tokens | Done (local accounts; no single sign-on configured) |
| Google provider | Done (polling only) |
| CalDAV provider | Done (no scheduling / iTIP) |
| Normalized model, recurrence, scopes | Done |
| Synchronization | Done |
| Policies, MCP clients, grants | Done |
| Agent API and MCP server (18 tools) | Done |
| Proposals, approvals, reconciliation | Done |
| Pulse publishing | Done |
| Webhooks | Done |
| Upcoming/started/ended notifications | Done |
| Admin API | Done |
| Web interface | Done |
| Metrics, health | Done |
| Audit log | Done, without retention |
| Retention | Partly done |
| Terralink (Terraform) | Implemented, tested (SDK conformance suite and per-resource tests) |
| Releases, packaging | Not started |

## Done

### Platform

- Single binary with embedded web interface; commands `serve`,
  `create-admin`, `config`, `openapi`, `version`, `healthcheck`.
- Bootstrap configuration from YAML, environment and flags; secrets by
  file or reference.
- SQLite with STRICT tables, migrations with snapshots, exclusive lock.
- Keyring with per-purpose keys wrapped by a master key; sealed credentials.
- Tamper-evident audit chain with verification endpoint.
- Change feed over server-sent events, filtered by permission.
- Health (`/healthz`, `/readyz`, `/api/v1/health`) and Prometheus metrics,
  including Chronicle's own gauges for proposals, sync failures, webhook
  deliveries, MCP calls and uncertain writes.
- Container image, compose example, CI (lint, race tests with Radicale,
  OpenAPI drift, web checks, Playwright, image build).

### People and access

- Local users with Argon2id passwords, TOTP, recovery codes, sessions,
  login throttling, personal API tokens (go-x `auth/webapi`).
- Roles `viewer`, `reviewer`, `manager`, `admin`; one permission per admin
  operation; masking of private events without `events:private`.
- First administrator from `bootstrap.password` or `create-admin`.

### Providers and synchronization

- Google: OAuth with PKCE and offline access, incremental sync with sync
  tokens, conditional patches with only changed fields, idempotent creates,
  all three scopes, invitation responses, Meet links, token revocation on
  removal. Unit tests against a fake API.
- CalDAV: discovery, `sync-collection` with ETag fallback, conditional
  writes, overrides and `EXDATE`s, series splits, generated `VTIMEZONE`s,
  same-origin enforcement, SSRF policy. Integration tests against Radicale.
- Scheduled, requested and retried synchronization with exponential
  back-off, `Retry-After`, `needs_reauth`, periodic full reconciliation,
  occurrence window rolling every 6 h, calendar rediscovery every 12 h.
- Manual sync of a calendar, an account or everything; account test and
  calendar list refresh.

### MCP and approvals

- Calendar policies, restrictions, grants and effective access.
- Agent API and MCP server with 18 tools; tool allow-lists, per-client rate
  limit, request log without arguments.
- Proposals for every change; approve, edit and approve, reject, retry,
  withdraw, expiry; stale detection; idempotency keys; execution log and
  reconciliation of uncertain writes; conflict detection.
- Application tests for approval, idempotency, stale proposals, rejection,
  auto-approve, hidden/availability-only calendars and the MCP endpoint.

### Publishing

- Transactional outbox to Pulse with credentials, CA and status; 20 event
  types; per-calendar publishing with privacy levels.
- Signed webhooks with filters, privacy, retries, redelivery, test events
  and SSRF policy.
- Upcoming/started/ended notifications.

### Web interface

- Approvals, Calendar (week and agenda), Calendars (accounts, calendar
  configuration), MCP & Events (clients, Pulse, webhooks, published events,
  event catalogue), Settings (all sections, users, authentication, API
  tokens, audit, health); command palette and keyboard shortcuts.
- Vitest unit tests and Playwright tests on three viewports, including the
  full approval flow against Radicale.

### Terraform (Terralink)

- `internal/terralink` serves a Terralink gateway at `/terralink` with
  discovery at `/.well-known/terralink`: resources `calendar`, `mcp_client`,
  `webhook`, `settings`; data sources `calendars`, `accounts`; authenticated
  with an API token that has `terralink:manage`.
- Remaining: tests, and documentation of each resource's attributes beyond
  the schema the gateway serves.

## Remaining

### Retention

- `retention.audit_days` is stored and shown but not applied; audit events
  are never pruned (go-x `auditchain` has `Prune`; it is not called).
- `retention.deleted_events_days` is stored but not applied; nothing uses it.
- `sync.history_days` bounds only the expansion of recurring series. Google
  synchronization lists all history (no `timeMin`), and old events are never
  deleted.

### Providers

- Google push notifications (watch channels) are not implemented;
  synchronization polls every `sync.interval_minutes`.
- Google's native `events.move` is implemented in the Google client but not
  used; moves are a create in the target and a delete in the source.
- CalDAV scheduling (iTIP/iMIP, `SCHEDULE-AGENT`) is not implemented;
  `send_updates` does nothing on CalDAV and attendee changes do not notify.
- CalDAV calendars get no time zone from the server
  (`calendar-timezone` is not read).
- `RDATE;VALUE=PERIOD` is ignored during expansion.
- Recurring events cannot be moved between calendars.

### MCP

- Rate limits are in memory and reset at restart; "unlimited" cannot be set
  (0 means the default 120).
- Proposals carry no reviewer restriction: a reviewer can approve changes
  regardless of who asked.

### Authentication

- Single sign-on: the identity store can create federated users and the
  web interface knows about identities, but no OIDC provider is configured
  by the server.

### Operations

- No tagged releases, release binaries or published images.
- `chronicle healthcheck` always probes `127.0.0.1:8090`.
- Builds set only `main.version`; commit and build date are empty.
- No backup command; back up the data directory (database, snapshots) and
  the master key.

## Known defects

Found while documenting; see the code references.

| Area | Defect | Where |
| --- | --- | --- |
| Providers | HTTP 501 is classified transient (checked after `>= 500`) instead of unsupported. | `internal/provider/provider.go:257-259` |
| CalDAV | Known ETags are compared to the unquoted listing ETag while stored ETags are quoted, so unchanged objects are fetched again during ETag-fallback syncs. | `internal/provider/caldav/caldav.go:268` |
| Catalog | The provider's time zone and an administrator's override share one column; rediscovery (every 12 h) or a refresh can overwrite the override. | `internal/catalog/catalog.go:646`, `:765` |
| Sync | An error reading known ETags returns without recording the failure; the calendar stays `syncing` until the next round. | `internal/syncer/syncer.go:220` |
| Sync | `Prune` is always called with a zero `since`, so bounded listings are never used. | `internal/syncer/syncer.go:251` |
| Event store | Series end is computed in UTC rather than the calendar's zone. | `internal/eventstore/eventstore.go:362` |
| Google | Setting visibility back to `default` is not sent; conference and organizer changes are not sent on updates. | `internal/provider/google/convert.go:250-251` |
| Google | Transport errors on patch and delete are never marked uncertain. | `internal/provider/google/google.go:293,303,379` |
| Proposals | A move locks source then target calendar; two opposite moves at once can deadlock. | `internal/proposals/execute.go:40-43` |
| Agent API | `search_events` and `list_occurrences` accept 400-day ranges, but the agenda allows at most 366 days. | `internal/agentapi/reads.go:206,240`; `internal/agenda/agenda.go:81` |
| Agent API | Rejected, expired and withdrawn proposals are reported as `failed`, often with an empty message. | `internal/agentapi/writes.go:78-79` |
| Agent API | The token's last-use IP is the socket address, not the proxy-resolved client IP. | `internal/agentapi/agentapi.go:74` |
| Webhooks | Pending deliveries of a webhook that was disabled afterwards are still sent and retried. | `internal/publish/webhooks.go:504-507` |
| Publishing | At `full` privacy, field-by-field changes of `confidential` events are published (only `private` is checked); summaries have the same gap. | `internal/publish/publish.go:352,366,390` |
| Notifications | `ended` notifications are keyed by the occurrence start; if only the end changes, the old time is kept. | `internal/publish/notify.go:126` |
