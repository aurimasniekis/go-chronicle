<!-- #region architecture -->

# Architecture

Chronicle is one Go process with an embedded web interface and one SQLite
database. This document describes its components, how data flows through
them, where state is stored and which jobs run in the background.

## Components

```mermaid
flowchart LR
    subgraph Clients
        B[Browser / web UI]
        T[Scripts with API tokens]
        A[AI agents]
    end
    subgraph Chronicle
        HTTP[HTTP server + middleware]
        ADMIN["/api/v1 admin API<br/>(httpapi)"]
        AUTH["/api/v1/auth<br/>(go-x auth/webapi)"]
        AGENT["/agent/v1 agent API<br/>(agentapi)"]
        MCP["/mcp MCP server<br/>(tools = agent API ops)"]
        POL[policy]
        CL[clients]
        PR[proposals]
        CAT[catalog]
        CON[connector]
        SY[syncer]
        ES[eventstore]
        AG[agenda]
        PUB[publish: Publisher,<br/>Notifier, Webhooks, Pulse]
        DB[(SQLite)]
    end
    G[Google Calendar API]
    D[CalDAV servers]
    P[Pulse / NATS]
    W[Webhook endpoints]

    B --> HTTP
    T --> HTTP
    A --> HTTP
    HTTP --> AUTH & ADMIN & AGENT & MCP
    MCP --> AGENT
    AGENT --> CL --> POL
    AGENT --> AG
    AGENT --> PR
    ADMIN --> CAT & PR & CL & PUB & AG
    PR --> POL
    PR --> CON
    SY --> CON
    CON --> G & D
    SY --> ES
    PR --> ES
    ES --> PUB
    PUB --> P & W
    CAT & ES & AG & PR & CL & PUB --> DB
```

| Package | Responsibility |
| --- | --- |
| `cmd/chronicle` | CLI: `serve`, `create-admin`, `backup`, `config`, `openapi`, `version`, `healthcheck`. |
| `internal/config` | Bootstrap configuration (YAML, `CHRONICLE_*` environment, flags). |
| `internal/app` | Wiring, HTTP routes and middleware, background jobs, retention. |
| `internal/store` | Opens SQLite, runs migrations, loads the keyring, audit chain, change feed and outbox tables. Its write transaction confirms the access of the caller a write is made for, and refuses a write that names no one: every context says whose it is (`ForCaller`, `ForClient`, `ForSignIn` or `OwnWork`). |
| `internal/settings` | Runtime settings sections stored in the `settings` table. |
| `internal/identity` | People, roles and permissions (RBAC). |
| `internal/catalog` | Accounts and calendars: what providers list and what administrators configure. |
| `internal/provider` | The provider interface, mutation model and error kinds. |
| `internal/provider/google` | Google Calendar API v3 adapter. |
| `internal/provider/caldav` | CalDAV adapter (go-webdav, go-ical). |
| `internal/connector` | Builds and caches provider clients; connects accounts (Google OAuth with PKCE, CalDAV discovery); outbound network policy for CalDAV. |
| `internal/calendar` | Normalized event model, times, recurrence expansion, diffs and content hashes. |
| `internal/eventstore` | Writes provider objects, their normalized components and materialized occurrences; detects and emits changes. |
| `internal/syncer` | Scheduled, requested and retried synchronization; reconciliation; occurrence window. |
| `internal/agenda` | Reads: occurrences in a range, events, busy intervals, free slots, conflicts. |
| `internal/policy` | Access levels, grants, restrictions and the decision for a change. |
| `internal/clients` | MCP clients, grants, tokens, rate limit and request log. |
| `internal/proposals` | The proposal state machine, executor and reconciler. |
| `internal/agentapi` | The agent API (`/agent/v1`), whose operations are also the MCP tools. |
| `internal/httpapi` | The admin API (`/api/v1`) with one permission per operation; the change feed filter; the Google OAuth callback. |
| `internal/publish` | Publisher (Pulse outbox + webhook queue), Pulse sink, webhook deliverer, upcoming/started/ended notifier. |
| `internal/terralink` | Terraform management of calendars, MCP clients, webhooks and settings ([integrations.md](integrations.md#terralink)). |
| `internal/webui` | Serves the embedded single-page application. |

Shared infrastructure comes from `github.com/aurimasniekis/go-x` modules
(HTTP server and middleware, auth, RBAC, keyring, audit chain, outbox, change
feed, health, metrics, MCP server, SQLite helpers).

## HTTP surface

| Path | Served by | Authentication |
| --- | --- | --- |
| `/api/v1/auth/...` | go-x `auth/webapi` | Sign-in, sessions, second factor, API tokens. |
| `/api/v1/...` | `httpapi` (huma) | Session cookie (with CSRF token for unsafe requests) or `Authorization: Bearer <API token>`; one permission per operation. |
| `GET /api/v1/changes` | go-x `changefeed` (SSE) | Signed in; each change is shown only to callers whose permissions, as stored when it is sent, cover its kind (`httpapi/visibility.go`, `app/streams.go`; [security](security.md#requests-that-stay-open)). |
| `GET /api/v1/accounts/google/callback` | `httpapi.GoogleCallback` | Session with `accounts:manage`. |
| `/agent/v1/...` | `agentapi` (huma) | MCP client token (bearer). |
| `/mcp` | go-x `mcpserver` | MCP client token (bearer). |
| `GET /healthz`, `GET /readyz` | go-x `health` | None. |
| `GET /metrics` | go-x `metrics` | `settings:read`. |
| Management listener (`http.management_listen`) | go-x `metrics`, `health` | None: `GET /metrics`, `/healthz` and `/readyz` only, on a separate private address; everything else is 404. |
| `POST /hooks/google` | `push` (Google notifications) | The channel's token, compared by hash; no session. |
| `/terralink/...`, `GET /.well-known/terralink` | `terralink` (Terraform gateway) | Discovery and schemas open; everything else a person's API token with `terralink:manage`. |
| everything else | `webui` | The SPA; unknown paths below `/api`, `/terralink`, `/.well-known`, `/mcp`, `/agent` answer 404. |

Middleware, outermost first (`internal/app/app.go`): request ID, client IP
resolution (trusting `X-Forwarded-For` only from `http.trusted_proxies`),
access log, HTTP metrics, panic recovery, security headers, `Cache-Control:
no-store` on `/api`, write progress, a 4 MiB request body limit, and audit
metadata (request ID, IP, user agent).

The MCP server is generated from the agent API's OpenAPI document
(`mcpserver.FromOpenAPI`) and calls the agent API in process with the
caller's token, so both paths share authorization, rate limiting and the
request log (`internal/app/mcp.go`).

## Data flow

### Synchronization

```mermaid
sequenceDiagram
    participant S as syncer
    participant C as connector
    participant P as provider
    participant E as eventstore
    participant U as publish
    participant DB as SQLite
    S->>DB: due calendars (request flag, next_sync_at)
    S->>E: Lock(calendar)
    S->>C: Provider(account)
    S->>P: Sync(token, known ETags)
    P-->>S: changed objects, deleted refs, new token, full?
    S->>DB: begin transaction
    loop each object
        S->>E: Put / Remove
        E->>DB: raw object, components, occurrences
        E->>U: EventChanged (unless first sync)
        U->>DB: outbox row, webhook deliveries, published_events
    end
    S->>E: Prune (full listings only)
    S->>DB: sync state, commit
```

- A calendar is due when its `next_sync_at` has passed, a sync was requested,
  or it has no sync state yet. The syncer looks every 15 s or when woken, and
  runs up to `sync.concurrency` calendars at once.
- The calendar is locked against applied proposals during the sync, so an
  older listing never overwrites a newer write.
- An object whose stored ETag equals the listed one is skipped. Components
  whose content hash (`calendar.ContentHash`) is unchanged update silently;
  others produce `created`, `updated`, `rescheduled`, `cancelled` or `deleted`
  changes.
- A cancelled occurrence that Google lists without a UID takes its series',
  from the same listing or from the store. One whose series is not known yet
  is kept, without showing or announcing it (nor its removal), and joins the
  series when that is listed. A full listing does the same for one stored apart
  from its series.
- The **first** synchronization of a calendar takes a baseline and emits
  nothing, unless `sync.publish_initial_history` is on.
- A full listing happens with no token, after the sync token expired, and
  every `sync.reconcile_hours`; objects missing from a full listing are
  removed.
- Failures back off exponentially (see
  [configuration](configuration.md#synchronization-sync)); an authentication failure marks the
  account `needs_reauth` and stops its synchronization until it is
  reconnected or its credentials are replaced.

### Proposals

```mermaid
sequenceDiagram
    participant A as agent (MCP / agent API)
    participant G as agentapi
    participant CL as clients + policy
    participant PR as proposals
    participant PV as provider
    participant E as eventstore
    A->>G: create_event / update_event / ...
    G->>CL: effective access to calendar
    G->>PR: Submit
    PR->>PR: plan against stored state, validate, conflicts
    PR->>CL: policy.Decide
    alt refused
        PR-->>A: error (403 / 404)
    else needs approval
        PR-->>A: outcome pending_approval
        Note over PR: person approves in the UI
    end
    PR->>PR: Execute: re-plan, compare base hash
    PR->>PV: Apply (conditional on ETag, stable new ID)
    PV-->>PR: objects
    PR->>E: Put (emits event changes with origin)
    PR-->>A: outcome applied / stale / failed / applying
```

Every change is stored as a proposal, including those applied at once; the
proposal list is also the history of what agents did. The state machine,
stale protection and reconciliation are described in
[mcp.md](mcp.md#outcomes) and in `internal/proposals/proposals.go`.

### Publishing

`publish.Publisher.Emit` runs inside the transaction of the change that caused
the event. It:

1. enqueues a message in the go-x outbox (`event_outbox`) when Pulse is
   enabled and wants the event,
2. inserts a `webhook_deliveries` row for every enabled webhook that matches,
   with the payload shaped at the lower of the calendar's and the webhook's
   privacy,
3. records the event in `published_events` for the publishing screen.

Nothing is published for a change that rolls back, and nothing is lost when
Pulse or a webhook endpoint is down. The outbox relay sends messages to Pulse;
the webhook deliverer posts due deliveries with retries.

## Storage

One SQLite database (`data/chronicle.db` by default, pure-Go driver
`modernc.org/sqlite`), opened with an exclusive lock file (a second process
is refused) and `synchronous=FULL`. Times are Unix milliseconds in UTC.

| Tables | Purpose | Migration |
| --- | --- | --- |
| `users`, `user_identities`, `user_recovery_codes`, `user_roles` | People and roles. | 0001 |
| `settings` | One JSON document per settings section; a section's secret sealed apart. | 0001 |
| `idempotency_keys` | Created by the foundation migration; not used by Chronicle's own code. | 0001 |
| `accounts` | Provider accounts; credentials sealed; the MCP policy their calendars follow. | 0002, 0007 |
| `calendars`, `calendar_sync_state` | Calendar configuration and sync state (kept apart so a sync never changes the calendar's version). | 0002 |
| `calendar_objects` | Provider objects as last read (Google JSON or iCalendar), with ETag. | 0002 |
| `calendar_events` | Normalized components (single event, series master, override), with the client that created the event (`owner`) and the last change Chronicle wrote (`origin`). | 0002, 0010 |
| `calendar_occurrences` | Materialized occurrences. | 0002 |
| `oauth_states` | In-progress Google connections (hashed state, sealed PKCE verifier). | 0002 |
| `mcp_clients`, `mcp_grants`, `mcp_account_grants` | MCP clients, per-calendar grants (`none` included) and per-account grants. | 0003, 0007, 0009 |
| `idempotency_records` | Results of client changes by idempotency key. | 0003 |
| `proposals`, `proposal_history`, `change_executions` | Proposals, their history and every provider call. | 0003 |
| `webhooks`, `webhook_deliveries` | Webhooks (secret sealed) and their delivery queue. | 0004, 0009 |
| `notifications` | Planned upcoming/started/ended notifications. | 0004 |
| `mcp_requests` | Tool calls of MCP clients (no arguments or results). | 0004 |
| `published_events` | Every emitted event. | 0004 |

go-x modules install their own tables: `auth_*` (sessions, API tokens,
throttling), `mcp_auth_*` (MCP client tokens, separate from people's tokens),
`event_outbox`, the keyring store, the audit chain and the change feed.

Before a migration runs, a snapshot of the database is written to
`<data dir>/snapshots/`; the three most recent are kept.

Encryption at rest uses a keyring with one key per purpose (`session`,
`api-token`, `recovery`, `totp`, `audit`, `secret`, `mcp-token`), wrapped by the
master key. See [security.md](security.md#credential-storage).

## Background jobs

Started by `App.Run` (`internal/app/app.go`):

| Job | Interval | What it does |
| --- | --- | --- |
| Syncer | every 15 s, or when woken | Synchronizes due calendars; every 6 h re-expands series for the moving window; every 12 h lists each account's calendars again. |
| Proposals | every 30 s, or when woken | Starts approved proposals left unstarted for over a minute; reconciles proposals `applying` for over 30 s; expires pending proposals; marks pending proposals stale when their event changed or disappeared. |
| Outbox relay | continuous | Publishes outbox messages to Pulse; gives up on messages older than 7 days. |
| Webhook deliverer | every 5 s, or when woken | Posts up to 50 due deliveries per round. |
| Notifier | every 20 s | Plans upcoming/started/ended notifications for the next 26 h (plus the largest offset) and fires due ones. |
| Housekeeping | hourly | Purges expired auth rows; keeps the latest 50,000 change-feed entries. |
| Retention | every 10 min | Deletes data past the retention settings (below). |
| Google push | every 10 min, or when woken | Opens, renews and closes Google watch channels (`internal/push`); notifications at `/hooks/google` mark the calendar for synchronization and wake the syncer. |

Retention (`App.Retain`):

| Data | Rule |
| --- | --- |
| Proposals not `pending`, `approved` or `applying` | older than `retention.proposals_days` (by `updated_at`) |
| Webhook deliveries `succeeded` or `dead`, `published_events`, published outbox rows | older than `retention.deliveries_days` |
| `mcp_requests` | older than `retention.requests_days` |
| Notifications no longer pending, idempotency records | older than 7 days |

| Audit chain | events older than `retention.audit_days`, as a prefix cut (what remains still verifies) |
| The copy of a calendar no longer synchronized (turned off, or gone at the provider) | `retention.deleted_events_days` after its last synchronization; turned on again, it starts with a first synchronization |

<!-- #endregion architecture -->

## Health and metrics

<!-- #region health -->

`/readyz` checks the database (required), that the data directory is
writable, free disk space (at least 512 MiB), and the Pulse connection
(optional: calendars work without Pulse; events wait in the outbox).
`GET /api/v1/health` returns the checks with details (`settings:read`).

`/metrics` (Prometheus format, `settings:read`; without authentication on the management listener when `http.management_listen` is set) exposes go-x's HTTP request
metrics and database sizes, and Chronicle's own gauges, read from the
database at scrape time (`internal/store/collector.go`):

| Metric | Labels | Meaning |
| --- | --- | --- |
| `chronicle_proposals` | `status` | Proposals by status. |
| `chronicle_proposal_oldest_pending_seconds` | | Age of the oldest pending proposal (0 when none). |
| `chronicle_calendars` | `status` | Active calendars by sync status. |
| `chronicle_calendar_sync_failures` | | Calendars whose last synchronization failed. |
| `chronicle_webhook_deliveries` | `status` | Webhook deliveries by status. |
| `chronicle_mcp_requests_last_hour` | `outcome` | MCP and agent API calls in the last hour. |
| `chronicle_change_executions_uncertain` | | Provider writes whose outcome is not yet known. |
| `chronicle_pulse_outbox_pending` | | Pulse events waiting in the outbox to be published. |

<!-- #endregion health -->
