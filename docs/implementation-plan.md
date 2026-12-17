# Implementation status

What exists in the code today and what remains, by area. "Done" means
implemented and, where noted, tested; it does not by itself mean released. The first tagged release is 0.1.0
(see `CHANGELOG.md`). Known defects are listed at the end.

## Summary

| Area | Status |
| --- | --- |
| Server, configuration, storage | Done |
| People, roles, sessions, API tokens | Done (local accounts and single sign-on through one OIDC provider) |
| Google provider | Done (push notifications with polling as fallback) |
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
- Single sign-on through one OpenID Connect provider from `auth.oidc`
  (go-x `auth/oidc`): linked identities only by default, optional
  just-in-time accounts with a role and e-mail domain or group rules,
  link and unlink API, audit; tested against go-x `oidctest`.

### Providers and synchronization

- Google: OAuth with PKCE and offline access, incremental sync with sync
  tokens, conditional patches with only changed fields, idempotent creates,
  all three scopes, invitation responses, Meet links, token revocation on
  removal, push notifications through watch channels (renewed, polled as a
  fallback). Unit tests against a fake API.
- CalDAV: discovery, calendar time zones (`calendar-timezone-id`,
  `calendar-timezone`), `sync-collection` with ETag fallback, conditional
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

- `sync.history_days` bounds full listings (Google `timeMin`) and the
  expansion of recurring series; CalDAV lists all history, so its old events
  are kept as long as the calendar is synchronized.

### Providers

- Moves are a create in the target and a delete in the source, also within
  one Google account (Google's native `events.move` is not used).
- CalDAV scheduling (iTIP/iMIP, `SCHEDULE-AGENT`) is not implemented;
  `send_updates` does nothing on CalDAV and attendee changes do not notify.
- `RDATE;VALUE=PERIOD` is ignored during expansion.
- Recurring events cannot be moved between calendars.

### MCP

- Rate limits are in memory and reset at restart.
- Proposals carry no reviewer restriction: a reviewer can approve changes
  regardless of who asked.

### Authentication

- Settings → Authentication links and unlinks single sign-on identities; the API is `/api/v1/auth/sso/<id>/link` and
  `/api/v1/auth/identities`.
- Password sign-in cannot be turned off.

### Operations

- Released as 0.1.0, the first tag. The release workflow builds archives and pushes images to GHCR and Docker Hub
  from a `v*` tag, as `docker.io/aurimasniekis/chronicle` and `ghcr.io/aurimasniekis/chronicle`, tagged with the full
  version and the minor line (`0.1.0`, `0.1`). GoReleaser and the image build stamp version, commit and date
  (`VERSION`, `COMMIT`, `DATE`); `make build` and `make image` do the same.
- `chronicle backup` writes a consistent copy of the database while the server runs and prunes old copies. The copy
  does not contain the master key, which is backed up separately ([backup](backup.md)).

## Known defects

None known. Defects found while documenting are fixed; what remains
unimplemented is listed above.
