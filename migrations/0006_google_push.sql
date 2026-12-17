-- Google push notifications: one watch channel per synchronized Google
-- calendar. Google POSTs to the public URL when the calendar changes;
-- Chronicle checks the channel's token (only its hash is kept) and syncs the
-- calendar at once. Channels expire, so they are renewed before they do.
CREATE TABLE google_channels (
    calendar_id  TEXT PRIMARY KEY REFERENCES calendars (id) ON DELETE CASCADE,
    channel_id   TEXT NOT NULL UNIQUE,
    resource_id  TEXT NOT NULL,
    token_hash   BLOB NOT NULL,
    address      TEXT NOT NULL,
    expires_at   INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    notified_at  INTEGER NOT NULL DEFAULT 0
) STRICT;
