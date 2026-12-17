-- Calendar accounts, calendars, their synchronized events and occurrences.
-- Times are INTEGER Unix milliseconds in UTC unless a column says otherwise.

-- An authenticated connection to a calendar provider. Credentials are sealed
-- (keyring purpose "secret") and bound to the row's ID.
CREATE TABLE accounts (
    id               TEXT PRIMARY KEY,
    slug             TEXT NOT NULL UNIQUE,
    provider         TEXT NOT NULL CHECK (provider IN ('google', 'caldav')),
    name             TEXT NOT NULL,
    identity         TEXT NOT NULL DEFAULT '',
    email            TEXT NOT NULL DEFAULT '',
    config           TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(config)),
    credentials      BLOB,
    credentials_hint TEXT NOT NULL DEFAULT '',
    enabled          INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
    status           TEXT NOT NULL DEFAULT 'pending',
    last_error       TEXT NOT NULL DEFAULT '',
    last_sync_at     INTEGER NOT NULL DEFAULT 0,
    last_attempt_at  INTEGER NOT NULL DEFAULT 0,
    sync_interval_s  INTEGER NOT NULL DEFAULT 0,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    version          INTEGER NOT NULL DEFAULT 1
) STRICT;

-- One calendar of an account. Configuration (alias, policy, publishing) is
-- Chronicle's; name, color, timezone and access come from the provider.
-- New calendars are hidden from MCP, unpublished and not synchronized.
CREATE TABLE calendars (
    id               TEXT PRIMARY KEY,
    account_id       TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    provider_id      TEXT NOT NULL,
    provider_name    TEXT NOT NULL DEFAULT '',
    display_name     TEXT NOT NULL DEFAULT '',
    alias            TEXT UNIQUE,
    description      TEXT NOT NULL DEFAULT '',
    color            TEXT NOT NULL DEFAULT '',
    color_override   TEXT NOT NULL DEFAULT '',
    timezone         TEXT NOT NULL DEFAULT '',
    access_role      TEXT NOT NULL DEFAULT 'reader',
    capabilities     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(capabilities)),
    is_primary       INTEGER NOT NULL DEFAULT 0 CHECK (is_primary IN (0, 1)),
    removed          INTEGER NOT NULL DEFAULT 0 CHECK (removed IN (0, 1)),
    sync_enabled     INTEGER NOT NULL DEFAULT 0 CHECK (sync_enabled IN (0, 1)),
    visible          INTEGER NOT NULL DEFAULT 1 CHECK (visible IN (0, 1)),
    policy           TEXT NOT NULL DEFAULT 'hidden'
        CHECK (policy IN ('hidden', 'availability_only', 'read_only', 'approval_required', 'auto_approve')),
    restrictions     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(restrictions)),
    publishing       TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(publishing)),
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    version          INTEGER NOT NULL DEFAULT 1,
    UNIQUE (account_id, provider_id)
) STRICT;

-- Synchronization state, apart from the configuration so a sync never changes
-- the calendar's version (its ETag).
CREATE TABLE calendar_sync_state (
    calendar_id        TEXT PRIMARY KEY REFERENCES calendars (id) ON DELETE CASCADE,
    status             TEXT NOT NULL DEFAULT 'pending',
    sync_token         TEXT NOT NULL DEFAULT '',
    ctag               TEXT NOT NULL DEFAULT '',
    initial_done       INTEGER NOT NULL DEFAULT 0,
    last_sync_at       INTEGER NOT NULL DEFAULT 0,
    last_attempt_at    INTEGER NOT NULL DEFAULT 0,
    last_full_sync_at  INTEGER NOT NULL DEFAULT 0,
    next_sync_at       INTEGER NOT NULL DEFAULT 0,
    window_start       INTEGER NOT NULL DEFAULT 0,
    window_end         INTEGER NOT NULL DEFAULT 0,
    failures           INTEGER NOT NULL DEFAULT 0,
    last_error         TEXT NOT NULL DEFAULT '',
    retry_after        INTEGER NOT NULL DEFAULT 0,
    events_count       INTEGER NOT NULL DEFAULT 0,
    last_duration_ms   INTEGER NOT NULL DEFAULT 0,
    request            INTEGER NOT NULL DEFAULT 0
) STRICT;

-- A provider object exactly as last read: a Google event resource (JSON) or a
-- CalDAV calendar object (iCalendar), so updates keep what Chronicle does not
-- model.
CREATE TABLE calendar_objects (
    id           TEXT PRIMARY KEY,
    calendar_id  TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    provider_ref TEXT NOT NULL,
    etag         TEXT NOT NULL DEFAULT '',
    raw          BLOB NOT NULL,
    synced_at    INTEGER NOT NULL,
    UNIQUE (calendar_id, provider_ref)
) STRICT;

-- A normalized event component: a single event, a series master
-- (recurrence_id = '') or a modified occurrence (recurrence_id set).
CREATE TABLE calendar_events (
    id               TEXT PRIMARY KEY,
    calendar_id      TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    object_id        TEXT NOT NULL REFERENCES calendar_objects (id) ON DELETE CASCADE,
    provider_id      TEXT NOT NULL DEFAULT '',
    uid              TEXT NOT NULL,
    recurrence_id    TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'confirmed',
    title            TEXT NOT NULL DEFAULT '',
    all_day          INTEGER NOT NULL DEFAULT 0,
    start_at         INTEGER NOT NULL,
    end_at           INTEGER NOT NULL,
    recurring        INTEGER NOT NULL DEFAULT 0,
    data             TEXT NOT NULL CHECK (json_valid(data)),
    content_hash     TEXT NOT NULL,
    origin           TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(origin)),
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    version          INTEGER NOT NULL DEFAULT 1,
    UNIQUE (calendar_id, uid, recurrence_id)
) STRICT;
CREATE INDEX calendar_events_object ON calendar_events (object_id);
CREATE INDEX calendar_events_range ON calendar_events (calendar_id, start_at);

-- Occurrences within the materialized window: one row for a single event,
-- one per instance of a series (modified instances point at their override).
CREATE TABLE calendar_occurrences (
    event_id       TEXT NOT NULL REFERENCES calendar_events (id) ON DELETE CASCADE,
    recurrence_id  TEXT NOT NULL DEFAULT '',
    calendar_id    TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    override_id    TEXT REFERENCES calendar_events (id) ON DELETE CASCADE,
    start_at       INTEGER NOT NULL,
    end_at         INTEGER NOT NULL,
    all_day        INTEGER NOT NULL DEFAULT 0,
    start_date     TEXT NOT NULL DEFAULT '',
    end_date       TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'confirmed',
    transparent    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (event_id, recurrence_id)
) STRICT;
CREATE INDEX calendar_occurrences_range ON calendar_occurrences (calendar_id, start_at, end_at);
CREATE INDEX calendar_occurrences_start ON calendar_occurrences (start_at);

-- OAuth states of a provider connection in progress (single use, short-lived).
CREATE TABLE oauth_states (
    state_hash  TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL,
    session_id  TEXT NOT NULL,
    account_id  TEXT NOT NULL DEFAULT '',
    verifier    BLOB NOT NULL,
    expires_at  INTEGER NOT NULL,
    created_at  INTEGER NOT NULL
) STRICT;
