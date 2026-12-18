-- Several Google OAuth clients (such as a personal and a work Cloud project).
-- The client in Settings → Google (or google.client_id) is the one named
-- 'default'; it stays in the settings table. Clients added in the web app or
-- the API are stored here; clients from the configuration file are not.
CREATE TABLE google_clients (
    name       TEXT PRIMARY KEY CHECK (name GLOB '[a-z0-9]*' AND name NOT GLOB '*[^a-z0-9_-]*'
        AND length(name) <= 32 AND name != 'default'),
    label      TEXT NOT NULL DEFAULT '',
    client_id  TEXT NOT NULL,
    secret     BLOB,                 -- sealed, context "google-client:<name>"
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    version    INTEGER NOT NULL DEFAULT 1
) STRICT;

-- The client that issued an account's refresh token: a refresh token works
-- only with its own client. '' for CalDAV accounts. No foreign key: the
-- default client and the configuration's clients have no row.
ALTER TABLE accounts ADD COLUMN google_client TEXT NOT NULL DEFAULT '';
UPDATE accounts SET google_client = 'default' WHERE provider = 'google';
CREATE INDEX accounts_google_client ON accounts (google_client) WHERE google_client != '';

-- The client a pending connection was started with; the callback exchanges
-- the code with it.
ALTER TABLE oauth_states ADD COLUMN google_client TEXT NOT NULL DEFAULT 'default';

-- The client a watch channel was opened with: it is stopped with the same one.
ALTER TABLE google_channels ADD COLUMN google_client TEXT NOT NULL DEFAULT 'default';
