-- Event publishing: webhooks, their deliveries, upcoming-event notifications
-- and the MCP request log. Pulse publications use go-x outbox's own table
-- (event_outbox).

CREATE TABLE webhooks (
    id              TEXT PRIMARY KEY,
    slug            TEXT NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    url             TEXT NOT NULL,
    enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    calendars       TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(calendars)),
    event_types     TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(event_types)),
    privacy         TEXT NOT NULL DEFAULT 'basic' CHECK (privacy IN ('busy', 'basic', 'full')),
    secret          BLOB NOT NULL,
    secret_hint     TEXT NOT NULL DEFAULT '',
    timeout_s       INTEGER NOT NULL DEFAULT 10,
    max_attempts    INTEGER NOT NULL DEFAULT 8,
    last_status     TEXT NOT NULL DEFAULT '',
    last_delivery_at INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    version         INTEGER NOT NULL DEFAULT 1
) STRICT;

CREATE TABLE webhook_deliveries (
    id              TEXT PRIMARY KEY,
    webhook_id      TEXT NOT NULL REFERENCES webhooks (id) ON DELETE CASCADE,
    event_id        TEXT NOT NULL,
    event_type      TEXT NOT NULL,
    payload         BLOB NOT NULL,
    status          TEXT NOT NULL CHECK (status IN ('pending', 'succeeded', 'failed', 'dead')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,
    response_status INTEGER NOT NULL DEFAULT 0,
    duration_ms     INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    delivered_at    INTEGER NOT NULL DEFAULT 0,
    UNIQUE (webhook_id, event_id)
) STRICT;
CREATE INDEX webhook_deliveries_due ON webhook_deliveries (status, next_attempt_at);
CREATE INDEX webhook_deliveries_created ON webhook_deliveries (created_at);

-- An upcoming-event notification planned for one occurrence. The key holds
-- the occurrence's start, so a rescheduled occurrence gets new rows and the
-- old ones are cancelled when they come due.
CREATE TABLE notifications (
    id            TEXT PRIMARY KEY,
    calendar_id   TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    event_id      TEXT NOT NULL,
    recurrence_id TEXT NOT NULL DEFAULT '',
    kind          TEXT NOT NULL,
    occurrence_start INTEGER NOT NULL,
    fire_at       INTEGER NOT NULL,
    status        TEXT NOT NULL CHECK (status IN ('pending', 'sent', 'cancelled', 'missed')),
    created_at    INTEGER NOT NULL,
    done_at       INTEGER NOT NULL DEFAULT 0,
    UNIQUE (event_id, recurrence_id, kind, occurrence_start)
) STRICT;
CREATE INDEX notifications_due ON notifications (status, fire_at);

-- Requests of MCP clients: who called what, on which calendar, with what
-- result. No arguments or results are kept here.
CREATE TABLE mcp_requests (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    at          INTEGER NOT NULL,
    client_id   TEXT NOT NULL,
    tool        TEXT NOT NULL,
    outcome     TEXT NOT NULL,
    status      INTEGER NOT NULL DEFAULT 0,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    request_id  TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX mcp_requests_client ON mcp_requests (client_id, at);
CREATE INDEX mcp_requests_at ON mcp_requests (at);

-- Every domain event Chronicle emitted, for the publishing screen and for
-- replays: what was sent to Pulse and webhooks is derived from it.
CREATE TABLE published_events (
    id          TEXT PRIMARY KEY,
    type        TEXT NOT NULL,
    subject     TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    event_id    TEXT NOT NULL DEFAULT '',
    summary     TEXT NOT NULL DEFAULT '',
    pulse       TEXT NOT NULL DEFAULT 'skipped' CHECK (pulse IN ('queued', 'skipped')),
    webhooks    INTEGER NOT NULL DEFAULT 0,
    created_at  INTEGER NOT NULL
) STRICT;
CREATE INDEX published_events_created ON published_events (created_at);
CREATE INDEX published_events_calendar ON published_events (calendar_id, created_at);
