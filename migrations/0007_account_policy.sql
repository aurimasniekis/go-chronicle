-- MCP policy per account: calendars follow their account's policy and
-- restrictions unless they override them, and clients can be granted a whole
-- account. New calendars of an account need no configuration.

ALTER TABLE accounts ADD COLUMN policy TEXT NOT NULL DEFAULT 'hidden'
    CHECK (policy IN ('hidden', 'availability_only', 'read_only', 'approval_required', 'auto_approve'));
ALTER TABLE accounts ADD COLUMN restrictions TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(restrictions));

-- 1: the calendar's own policy and restrictions apply; 0: its account's.
ALTER TABLE calendars ADD COLUMN policy_override INTEGER NOT NULL DEFAULT 0 CHECK (policy_override IN (0, 1));

-- An account starts with what most of its calendars have; calendars that
-- differ keep their configuration as an override, so nothing changes.
UPDATE accounts SET
    policy = COALESCE((SELECT c.policy FROM calendars c WHERE c.account_id = accounts.id
        GROUP BY c.policy, c.restrictions ORDER BY COUNT(*) DESC, c.policy, c.restrictions LIMIT 1), 'hidden'),
    restrictions = COALESCE((SELECT c.restrictions FROM calendars c WHERE c.account_id = accounts.id
        GROUP BY c.policy, c.restrictions ORDER BY COUNT(*) DESC, c.policy, c.restrictions LIMIT 1), '{}');
UPDATE calendars SET policy_override = 1 WHERE EXISTS (SELECT 1 FROM accounts a WHERE a.id = calendars.account_id
    AND (a.policy != calendars.policy OR a.restrictions != calendars.restrictions));

-- What a client may do with every calendar of an account, at most. A grant
-- of one calendar overrides it, 'none' included.
CREATE TABLE mcp_account_grants (
    client_id  TEXT NOT NULL REFERENCES mcp_clients (id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    access     TEXT NOT NULL CHECK (access IN ('availability', 'read', 'propose', 'write')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (client_id, account_id)
) STRICT;
CREATE INDEX mcp_account_grants_account ON mcp_account_grants (account_id);

-- Calendar grants may now be 'none': keeps one calendar of a granted account
-- from the client.
CREATE TABLE mcp_grants_new (
    client_id   TEXT NOT NULL REFERENCES mcp_clients (id) ON DELETE CASCADE,
    calendar_id TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    access      TEXT NOT NULL CHECK (access IN ('none', 'availability', 'read', 'propose', 'write')),
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (client_id, calendar_id)
) STRICT;
INSERT INTO mcp_grants_new SELECT client_id, calendar_id, access, created_at, updated_at FROM mcp_grants;
DROP TABLE mcp_grants;
ALTER TABLE mcp_grants_new RENAME TO mcp_grants;
CREATE INDEX mcp_grants_calendar ON mcp_grants (calendar_id);
