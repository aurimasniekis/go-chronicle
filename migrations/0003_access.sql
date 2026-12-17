-- MCP clients, their calendar grants, proposals and change executions.

-- An external consumer (an AI agent or a service). Its tokens live in
-- mcp_auth_tokens (go-x auth/sqlstore with Chronicle's table names); its
-- identity is the client row, never a name sent by the caller.
CREATE TABLE mcp_clients (
    id              TEXT PRIMARY KEY,
    slug            TEXT NOT NULL UNIQUE,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    enabled         INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    tools           TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(tools)),
    rate_per_minute INTEGER NOT NULL DEFAULT 120,
    expires_at      INTEGER NOT NULL DEFAULT 0,
    last_used_at    INTEGER NOT NULL DEFAULT 0,
    request_count   INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    version         INTEGER NOT NULL DEFAULT 1
) STRICT;

-- What a client may do with one calendar, at most. The calendar's policy and
-- the provider's permissions can only lower it.
CREATE TABLE mcp_grants (
    client_id   TEXT NOT NULL REFERENCES mcp_clients (id) ON DELETE CASCADE,
    calendar_id TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    access      TEXT NOT NULL CHECK (access IN ('availability', 'read', 'propose', 'write')),
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (client_id, calendar_id)
) STRICT;
CREATE INDEX mcp_grants_calendar ON mcp_grants (calendar_id);

-- Results of mutations by idempotency key, per client.
CREATE TABLE idempotency_records (
    client_id    TEXT NOT NULL,
    key          TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    response     TEXT NOT NULL CHECK (json_valid(response)),
    created_at   INTEGER NOT NULL,
    PRIMARY KEY (client_id, key)
) STRICT;
CREATE INDEX idempotency_records_created ON idempotency_records (created_at);

-- A requested change of a calendar. The upstream calendar is not touched
-- until a person approves it and the executor applies it.
CREATE TABLE proposals (
    id               TEXT PRIMARY KEY,
    number           INTEGER NOT NULL UNIQUE,
    operation        TEXT NOT NULL CHECK (operation IN ('create', 'update', 'delete', 'move', 'respond')),
    calendar_id      TEXT NOT NULL REFERENCES calendars (id),
    target_calendar_id TEXT REFERENCES calendars (id),
    event_id         TEXT,
    recurrence_id    TEXT NOT NULL DEFAULT '',
    scope            TEXT NOT NULL DEFAULT '',
    client_id        TEXT,
    requester        TEXT NOT NULL CHECK (json_valid(requester)),
    status           TEXT NOT NULL CHECK (status IN
        ('pending', 'approved', 'applying', 'applied', 'rejected', 'withdrawn', 'expired', 'stale', 'failed')),
    title            TEXT NOT NULL DEFAULT '',
    start_at         INTEGER NOT NULL DEFAULT 0,
    end_at           INTEGER NOT NULL DEFAULT 0,
    original         TEXT CHECK (original IS NULL OR json_valid(original)),
    proposed         TEXT CHECK (proposed IS NULL OR json_valid(proposed)),
    request          TEXT NOT NULL CHECK (json_valid(request)),
    changes          TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(changes)),
    conflicts        TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(conflicts)),
    base_etag        TEXT NOT NULL DEFAULT '',
    base_hash        TEXT NOT NULL DEFAULT '',
    effective_access TEXT NOT NULL DEFAULT '',
    send_updates     TEXT NOT NULL DEFAULT 'none',
    justification    TEXT NOT NULL DEFAULT '',
    correlation_id   TEXT NOT NULL DEFAULT '',
    idempotency_key  TEXT NOT NULL DEFAULT '',
    edited           INTEGER NOT NULL DEFAULT 0,
    decided_by       TEXT NOT NULL DEFAULT '',
    decided_at       INTEGER NOT NULL DEFAULT 0,
    decision_reason  TEXT NOT NULL DEFAULT '',
    result_event_id  TEXT NOT NULL DEFAULT '',
    last_error       TEXT NOT NULL DEFAULT '',
    expires_at       INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    version          INTEGER NOT NULL DEFAULT 1
) STRICT;
CREATE INDEX proposals_status ON proposals (status, created_at);
CREATE INDEX proposals_calendar ON proposals (calendar_id, status);
CREATE INDEX proposals_event ON proposals (event_id);
CREATE INDEX proposals_client ON proposals (client_id, created_at);

-- Everything that happened to a proposal, oldest first: creation, edits,
-- decisions, staleness, execution attempts.
CREATE TABLE proposal_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    proposal_id TEXT NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    at          INTEGER NOT NULL,
    action      TEXT NOT NULL,
    actor       TEXT NOT NULL CHECK (json_valid(actor)),
    details     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(details))
) STRICT;
CREATE INDEX proposal_history_proposal ON proposal_history (proposal_id, id);

-- One attempt to change a provider. Written before the provider is called,
-- so a crash or timeout leaves an 'uncertain' row that is reconciled with the
-- provider before anything is retried.
CREATE TABLE change_executions (
    id            TEXT PRIMARY KEY,
    proposal_id   TEXT REFERENCES proposals (id) ON DELETE SET NULL,
    client_id     TEXT,
    calendar_id   TEXT NOT NULL,
    operation     TEXT NOT NULL,
    provider_ref  TEXT NOT NULL DEFAULT '',
    state         TEXT NOT NULL CHECK (state IN ('running', 'succeeded', 'failed', 'uncertain')),
    request       TEXT NOT NULL CHECK (json_valid(request)),
    result        TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(result)),
    error         TEXT NOT NULL DEFAULT '',
    started_at    INTEGER NOT NULL,
    finished_at   INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE INDEX change_executions_state ON change_executions (state);
CREATE INDEX change_executions_proposal ON change_executions (proposal_id);
