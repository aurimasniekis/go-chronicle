-- A database written by Chronicle v0.2.1, used by upgrade_test.go. Everything in it is made up. Its keys are
-- wrapped with the throwaway master key in that test, which protects nothing else.
BEGIN TRANSACTION;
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
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    version          INTEGER NOT NULL DEFAULT 1
, policy TEXT NOT NULL DEFAULT 'hidden'
    CHECK (policy IN ('hidden', 'availability_only', 'read_only', 'approval_required', 'auto_approve')), restrictions TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(restrictions)), google_client TEXT NOT NULL DEFAULT '') STRICT;
CREATE TABLE audit_events (
	seq INTEGER PRIMARY KEY,
	id TEXT NOT NULL UNIQUE,
	at INTEGER NOT NULL,
	action TEXT NOT NULL,
	outcome TEXT NOT NULL,
	reason TEXT NOT NULL,
	actor_kind TEXT NOT NULL,
	actor_id TEXT NOT NULL,
	actor_name TEXT NOT NULL,
	actor_via TEXT NOT NULL,
	actor_run TEXT NOT NULL,
	actor_channel TEXT NOT NULL,
	target_kind TEXT NOT NULL,
	target_id TEXT NOT NULL,
	target_name TEXT NOT NULL,
	request_id TEXT NOT NULL,
	correlation_id TEXT NOT NULL,
	ip TEXT NOT NULL,
	user_agent TEXT NOT NULL,
	via TEXT NOT NULL,
	details TEXT NOT NULL,
	sealed BLOB NOT NULL,
	prev_hash BLOB NOT NULL,
	hash BLOB NOT NULL
) STRICT;
INSERT INTO "audit_events" VALUES(1,'01MAVDRWRWDZQ27GJQYWGT997D',1798364230428,'user.create','success','','system','bootstrap','bootstrap','','','','user','usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','','','','','{}',X'01000000014771BEB11C9D3DF7C1CE11B5BA68BB98B5C6E6110FDCBEA5271ADEA35DCE88C00A8ADF793F79DFA905592939500DC1',X'0000000000000000000000000000000000000000000000000000000000000000',X'54E4D0B3383CCB509B2E1600A9D78A894C0A49D68D6E57DFBBD4CEA7D1BA4B85');
INSERT INTO "audit_events" VALUES(2,'01MAVDRXA89PS0R9KAR2GNJHN3',1798364230984,'login','success','','user','usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','','','','','','01MAVDRWXRMDR92FMB0WNX1D0M','','127.0.0.1','Go-http-client/1.1','http','{}',X'0100000001660136865A02CD8071B99C45829F1CA9218A0419D10E1ABADAA9BE1E005B43C8C44336F5F7E84FC93665BAEA1E40BE1AE8D521A0A31C472535990B75ADA19928CF920D0757ADEBE7AD7F6AC8C9387E',X'54E4D0B3383CCB509B2E1600A9D78A894C0A49D68D6E57DFBBD4CEA7D1BA4B85',X'AC0F57A53912B91BD5110DE36F8940360866E808909CCE5FA70B5F555F8DCAFF');
INSERT INTO "audit_events" VALUES(3,'01MAVDRXE97K1VXNB0M32SZ5MN',1798364231113,'user.create','success','','user','usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','','','user','usr_01mavdrxe9exnp0gxcr24aa30w','alice','01MAVDRXASBAK2DD5SFYQ6EQ9B','','127.0.0.1','Go-http-client/1.1','http','{}',X'01000000013EE3B60D297034255AE3CDAF8C9491C1E13BE5D19CCE6B9B1ED7E1E3D76CC9FD89D9B97F2AED3E64A8B785794F58A8DE',X'AC0F57A53912B91BD5110DE36F8940360866E808909CCE5FA70B5F555F8DCAFF',X'90E996C3EC0030CF1111C290918DA104F68B678F00833CE374CAC66B232AA5CF');
INSERT INTO "audit_events" VALUES(4,'01MAVDRXFA0FA5GNB0W0HPG76C',1798364231146,'token.issue','success','','user','usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','','','api_token','tok_01mavdrxev9fgsezk596zbf2xb','','01MAVDRXEVVDTJZE9BE69PJCTM','','127.0.0.1','Go-http-client/1.1','http','{}',X'',X'90E996C3EC0030CF1111C290918DA104F68B678F00833CE374CAC66B232AA5CF',X'7470F81667DE795092DF46E0585487F99DCF059090C9EB2B444609A66857B7FA');
INSERT INTO "audit_events" VALUES(5,'01MAVDRXFW5Q2J054P1SQNRNTF',1798364231164,'mcp_client.create','success','','user','usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','','','mcp_client','mcp_01mavdrxfw5kqb6nnyky7d6pse','Fixture agent','01MAVDRXFW8N50QMP4N28XNFZD','','127.0.0.1','Go-http-client/1.1','http','{}',X'0100000001018337CB0839F0AB43CC5E3219954BD913109B31C45FEE2FB82219FEC0B4FCACE6F571772E48DC9218151CF6F71E97034C0317C4EA3C6A0093D67CB44507',X'7470F81667DE795092DF46E0585487F99DCF059090C9EB2B444609A66857B7FA',X'9695035E3C48E98DBFFF3C4BB404887B8190EFD75C4A58A424FABC4E91680425');
INSERT INTO "audit_events" VALUES(6,'01MAVDRXSE05PDCCYV5C589B3B',1798364231470,'login','success','','user','usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','','','','','','01MAVDRXG8R7Z2E8XT2W7RV8HY','','127.0.0.1','Go-http-client/1.1','http','{}',X'0100000001006F86137FE4F3398C650606DDE4EE63B695765896A50348C28A958E06C6AA1B75A47751241B047EF1F84042D1707BFDBA14D3790AF7FBF19AF0009209470FEAE7C02AF067E1601E3FE2412F7F3E93',X'9695035E3C48E98DBFFF3C4BB404887B8190EFD75C4A58A424FABC4E91680425',X'9A01126F5FD75AAA8DC2BCF7BE3C214631928D4497306BFFAA9BB92E2043F179');
CREATE TABLE audit_prune (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	through_seq INTEGER NOT NULL,
	through_hash BLOB NOT NULL,
	through_at INTEGER NOT NULL,
	pruned INTEGER NOT NULL
) STRICT;
CREATE TABLE auth_api_tokens (
    id           TEXT    NOT NULL PRIMARY KEY,
    digest       BLOB    UNIQUE,
    name         TEXT    NOT NULL,
    owner_id     TEXT    NOT NULL,
    parent_id    TEXT    NOT NULL,
    purpose      TEXT    NOT NULL,
    hint         TEXT    NOT NULL,
    scope        TEXT    NOT NULL,
    cidrs        TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL,
    last_used_ip TEXT    NOT NULL,
    revoked_at   INTEGER NOT NULL
) STRICT;
INSERT INTO "auth_api_tokens" VALUES('tok_01mavdrxev9fgsezk596zbf2xb',X'0100000001D1329EFB79AE6D6580F47E7D139A586610AD99A2DDAFC2D642E4E7FF42580838','Fixture script','usr_01mavdrwrtzpxkh8ne3cpykznf','','','aHOA','{"permissions":[{"object":"*","action":"*"}]}','',1798364231131,1800956231131,0,'',0);
CREATE TABLE auth_login_throttle (
    key             TEXT    NOT NULL PRIMARY KEY,
    failures        INTEGER NOT NULL,
    last_failure_at INTEGER NOT NULL,
    pending         INTEGER NOT NULL,
    last_attempt_at INTEGER NOT NULL,
    started         INTEGER NOT NULL
) STRICT;
INSERT INTO "auth_login_throttle" VALUES('ip:127.0.0.1',0,1798364230584,0,1798364231176,2);
CREATE TABLE auth_oidc_states (
    state_digest   BLOB    NOT NULL PRIMARY KEY,
    nonce_digest   BLOB    NOT NULL,
    binding_digest BLOB    NOT NULL,
    verifier       BLOB    NOT NULL,
    provider_id    TEXT    NOT NULL,
    purpose        TEXT    NOT NULL,
    return_to      TEXT    NOT NULL,
    user_id        TEXT    NOT NULL,
    session_id     TEXT    NOT NULL,
    redirect_uri   TEXT    NOT NULL,
    reauth         INTEGER NOT NULL CHECK (reauth IN (0, 1)),
    started_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL
) STRICT;
CREATE TABLE auth_sessions (
    id            TEXT    NOT NULL PRIMARY KEY,
    digest        BLOB    NOT NULL UNIQUE,
    csrf_secret   BLOB    NOT NULL,
    user_id       TEXT    NOT NULL,
    method        TEXT    NOT NULL,
    provider      TEXT    NOT NULL,
    scope         TEXT    NOT NULL,
    auth_at       INTEGER NOT NULL,
    mfa_at        INTEGER NOT NULL,
    limited       INTEGER NOT NULL CHECK (limited IN (0, 1)),
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    ip            TEXT    NOT NULL,
    user_agent    TEXT    NOT NULL,
    data          TEXT    NOT NULL,
    revoked_at    INTEGER NOT NULL,
    revoke_reason TEXT    NOT NULL
) STRICT;
INSERT INTO "auth_sessions" VALUES('ses_01mavdrx9xdfw13r377j05v848',X'01000000017AE139A11D06C893FE3B8A7F988F0C12997A88357AF1D3193111ADBD0413F481',X'01F80474E6C33F8BC74F0333CF1FC1DB2B73A21C2B7ACAD9B738ED8B78C55C58','usr_01mavdrwrtzpxkh8ne3cpykznf','password','','',1798364230973,0,0,1798364230973,1798364230973,1800956230973,'127.0.0.1','Go-http-client/1.1','null',1798364231445,'rotated');
INSERT INTO "auth_sessions" VALUES('ses_01mavdrxs529sdbmrmjk20mc8x',X'01000000017DC33B5C826CC56F41D93592A7681BA25E83DFAD04F5B16FAE82820AB49C571F',X'3E8FA1EA519BD59D150DC168B34FFB16930901ACA807AF3D0FAFB5409E237F30','usr_01mavdrwrtzpxkh8ne3cpykznf','password','','',1798364231461,0,0,1798364231461,1798364231461,1800956231461,'127.0.0.1','Go-http-client/1.1','null',0,'');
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
CREATE TABLE calendar_objects (
    id           TEXT PRIMARY KEY,
    calendar_id  TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    provider_ref TEXT NOT NULL,
    etag         TEXT NOT NULL DEFAULT '',
    raw          BLOB NOT NULL,
    synced_at    INTEGER NOT NULL,
    UNIQUE (calendar_id, provider_ref)
) STRICT;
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
    version          INTEGER NOT NULL DEFAULT 1, timezone_override TEXT NOT NULL DEFAULT '', policy_override INTEGER NOT NULL DEFAULT 0 CHECK (policy_override IN (0, 1)),
    UNIQUE (account_id, provider_id)
) STRICT;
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
CREATE TABLE changes (
    seq     INTEGER PRIMARY KEY AUTOINCREMENT,
    at      INTEGER NOT NULL,
    scope   TEXT    NOT NULL DEFAULT '',
    type    TEXT    NOT NULL,
    id      TEXT    NOT NULL,
    action  TEXT    NOT NULL,
    version INTEGER NOT NULL DEFAULT 0
) STRICT;
INSERT INTO "changes" VALUES(1,1798364230428,'','user','usr_01mavdrwrtzpxkh8ne3cpykznf','created',0);
INSERT INTO "changes" VALUES(2,1798364231113,'','user','usr_01mavdrxe9exnp0gxcr24aa30w','created',0);
INSERT INTO "changes" VALUES(3,1798364231164,'','mcp_client','mcp_01mavdrxfw5kqb6nnyky7d6pse','created',1);
CREATE TABLE event_outbox (
    id              TEXT    PRIMARY KEY,
    subject         TEXT    NOT NULL,
    type            TEXT    NOT NULL DEFAULT '',
    headers         TEXT    NOT NULL DEFAULT '{}',
    payload         BLOB    NOT NULL,
    created_at      INTEGER NOT NULL,
    next_attempt_at INTEGER NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    last_error      TEXT    NOT NULL DEFAULT '',
    published_at    INTEGER,
    dead_at         INTEGER
) STRICT;
CREATE TABLE google_channels (
    calendar_id  TEXT PRIMARY KEY REFERENCES calendars (id) ON DELETE CASCADE,
    channel_id   TEXT NOT NULL UNIQUE,
    resource_id  TEXT NOT NULL,
    token_hash   BLOB NOT NULL,
    address      TEXT NOT NULL,
    expires_at   INTEGER NOT NULL,
    created_at   INTEGER NOT NULL,
    notified_at  INTEGER NOT NULL DEFAULT 0
, google_client TEXT NOT NULL DEFAULT 'default') STRICT;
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
CREATE TABLE idempotency_records (
    client_id    TEXT NOT NULL,
    key          TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    response     TEXT NOT NULL CHECK (json_valid(response)),
    created_at   INTEGER NOT NULL,
    PRIMARY KEY (client_id, key)
) STRICT;
CREATE TABLE keyring_canary (
    id         INTEGER NOT NULL PRIMARY KEY CHECK (id = 1),
    wrapper_id TEXT    NOT NULL,
    wrapped    BLOB    NOT NULL
) STRICT;
INSERT INTO "keyring_canary" VALUES(1,'local:be46d0a6ed8fc7fe',X'010F922A967C44A2ADD2A6530A2B59AF73BFBBE44452E245A93B44DE6C80F1A1DBBC50CFA72D231127286D132CC0B13B60DDD4C2D185946C647D4748454965BC7550C822698D22467B5EB3D705CC34F93A1643E94BE7C247E4B547C65D3B51D07AE620765E7E22267AE0');
CREATE TABLE keyring_keys (
    purpose    TEXT    NOT NULL,
    version    INTEGER NOT NULL CHECK (version > 0),
    wrapper_id TEXT    NOT NULL,
    wrapped    BLOB,
    created_at INTEGER NOT NULL,
    retired_at INTEGER,
    PRIMARY KEY (purpose, version)
) STRICT;
INSERT INTO "keyring_keys" VALUES('session',1,'local:be46d0a6ed8fc7fe',X'01BB98B407BDE589B795A8DEEE2DFF3118D5ADE1AC4175DFEB7B848EAC95ACA86D882A3E7C6BAF08EB40233BB510489E70194BF7DE2344A6072BAD6457',1798364230071,NULL);
INSERT INTO "keyring_keys" VALUES('api-token',1,'local:be46d0a6ed8fc7fe',X'013614CCCD2B7A4190566EE8F544DD649608EE5440F0EF82F9456693655C2837AEC362DCD7BAC0D628CDE7303F95EAC35C157A20E9356CB968F783EE78',1798364230088,NULL);
INSERT INTO "keyring_keys" VALUES('recovery',1,'local:be46d0a6ed8fc7fe',X'01207E4A7108151A38C72B27CEC1E27AC2A05B0DFC63F756AA4F43BCDDBEF9B25BC738107C254E42E70644B430335A2F2399ECCA2E0584EA9A5A160879',1798364230104,NULL);
INSERT INTO "keyring_keys" VALUES('totp',1,'local:be46d0a6ed8fc7fe',X'0170D4141200CDA97D520909FFB979751BC27B7FDCA82501F85E9D66B20FEB252BA141C68A3B005402C3B9BF11E2EE3E7C8A83E54C57827171D7CE9EC9',1798364230115,NULL);
INSERT INTO "keyring_keys" VALUES('audit',1,'local:be46d0a6ed8fc7fe',X'01F1B7D15B4B554F519857118BF3E3D3E458A5E1ADCDDCBC753366C76B6B20B2498D5176968734D0CE1A0817AA8B086D61041952C496ADD625973413B2',1798364230127,NULL);
INSERT INTO "keyring_keys" VALUES('secret',1,'local:be46d0a6ed8fc7fe',X'01CCA5BDA9120B70CB0891A8A74E1930FECF9FD3CA602AAA83D479CE50DAB560D13BB8A8CE33F9F1CE63497082941CAF5D43668364B48E4E935679808C',1798364230140,NULL);
INSERT INTO "keyring_keys" VALUES('mcp-token',1,'local:be46d0a6ed8fc7fe',X'01D49AC6826738BEF36C587A201E9680D6AB890705AE2AE9686EDDD2084112D8EAE9B892EA83F18F53751B756160BDF142A454E3789412B52A57344A7E',1798364230151,NULL);
CREATE TABLE mcp_account_grants (
    client_id  TEXT NOT NULL REFERENCES mcp_clients (id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    access     TEXT NOT NULL CHECK (access IN ('availability', 'read', 'propose', 'write')),
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (client_id, account_id)
) STRICT;
CREATE TABLE mcp_auth_oidc_states (
    state_digest   BLOB    NOT NULL PRIMARY KEY,
    nonce_digest   BLOB    NOT NULL,
    binding_digest BLOB    NOT NULL,
    verifier       BLOB    NOT NULL,
    provider_id    TEXT    NOT NULL,
    purpose        TEXT    NOT NULL,
    return_to      TEXT    NOT NULL,
    user_id        TEXT    NOT NULL,
    session_id     TEXT    NOT NULL,
    redirect_uri   TEXT    NOT NULL,
    reauth         INTEGER NOT NULL CHECK (reauth IN (0, 1)),
    started_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL
) STRICT;
CREATE TABLE mcp_auth_sessions (
    id            TEXT    NOT NULL PRIMARY KEY,
    digest        BLOB    NOT NULL UNIQUE,
    csrf_secret   BLOB    NOT NULL,
    user_id       TEXT    NOT NULL,
    method        TEXT    NOT NULL,
    provider      TEXT    NOT NULL,
    scope         TEXT    NOT NULL,
    auth_at       INTEGER NOT NULL,
    mfa_at        INTEGER NOT NULL,
    limited       INTEGER NOT NULL CHECK (limited IN (0, 1)),
    created_at    INTEGER NOT NULL,
    last_seen_at  INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    ip            TEXT    NOT NULL,
    user_agent    TEXT    NOT NULL,
    data          TEXT    NOT NULL,
    revoked_at    INTEGER NOT NULL,
    revoke_reason TEXT    NOT NULL
) STRICT;
CREATE TABLE mcp_auth_throttle (
    key             TEXT    NOT NULL PRIMARY KEY,
    failures        INTEGER NOT NULL,
    last_failure_at INTEGER NOT NULL,
    pending         INTEGER NOT NULL,
    last_attempt_at INTEGER NOT NULL,
    started         INTEGER NOT NULL
) STRICT;
CREATE TABLE mcp_auth_tokens (
    id           TEXT    NOT NULL PRIMARY KEY,
    digest       BLOB    UNIQUE,
    name         TEXT    NOT NULL,
    owner_id     TEXT    NOT NULL,
    parent_id    TEXT    NOT NULL,
    purpose      TEXT    NOT NULL,
    hint         TEXT    NOT NULL,
    scope        TEXT    NOT NULL,
    cidrs        TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    expires_at   INTEGER NOT NULL,
    last_used_at INTEGER NOT NULL,
    last_used_ip TEXT    NOT NULL,
    revoked_at   INTEGER NOT NULL
) STRICT;
INSERT INTO "mcp_auth_tokens" VALUES('tok_01mavdrxfwc6vwvh3pwscvyd1r',X'01000000013AC8333BAEAAAB620DD653365F895CF336F47712A67EED1A17A912A3845C113B','initial','mcp_01mavdrxfw5kqb6nnyky7d6pse','','','KajY','{}','',1798364231164,0,0,'',0);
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
INSERT INTO "mcp_clients" VALUES('mcp_01mavdrxfw5kqb6nnyky7d6pse','fixture-agent','Fixture agent','',1,'[]',120,0,0,0,1798364231164,1798364231164,1);
CREATE TABLE "mcp_grants" (
    client_id   TEXT NOT NULL REFERENCES mcp_clients (id) ON DELETE CASCADE,
    calendar_id TEXT NOT NULL REFERENCES calendars (id) ON DELETE CASCADE,
    access      TEXT NOT NULL CHECK (access IN ('none', 'availability', 'read', 'propose', 'write')),
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (client_id, calendar_id)
) STRICT;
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
CREATE TABLE oauth_states (
    state_hash  TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL,
    session_id  TEXT NOT NULL,
    verifier    BLOB NOT NULL,
    expires_at  INTEGER NOT NULL,
    created_at  INTEGER NOT NULL
, google_client TEXT NOT NULL DEFAULT 'default') STRICT;
CREATE TABLE proposal_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    proposal_id TEXT NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    at          INTEGER NOT NULL,
    action      TEXT NOT NULL,
    actor       TEXT NOT NULL CHECK (json_valid(actor)),
    details     TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(details))
) STRICT;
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
CREATE TABLE schema_migrations (
    version INTEGER NOT NULL PRIMARY KEY,
    name TEXT NOT NULL,
    checksum TEXT NOT NULL,
    applied_at INTEGER NOT NULL
) STRICT;
INSERT INTO "schema_migrations" VALUES(1,'foundation','a9c90eebd235e67bffb61c71cb70010beb5dd31844fcbb395c85ef3cefc76f87',1798364229917);
INSERT INTO "schema_migrations" VALUES(2,'calendars','3ced7b23b9727e795499fcc1bdfcfa313efc47c56b45d7f117b5e643b667539d',1798364229938);
INSERT INTO "schema_migrations" VALUES(3,'access','6f093f4bc67e4019203e6463ef19f656e3cfd3ef6e0e52efea5a32b6aaa23a7f',1798364229953);
INSERT INTO "schema_migrations" VALUES(4,'publishing','0a59a1ad97336f8be70d9ef384ca7c210da8e7d7bba4b63858f302bf101c1671',1798364229968);
INSERT INTO "schema_migrations" VALUES(5,'timezones','efaea5152df7192258392664f43f0331f15c49f4fd97e5fa5e95fb59595b567b',1798364229991);
INSERT INTO "schema_migrations" VALUES(6,'google_push','6c7ab1f6fb6b4c8e4ba4f319b6e0cb756dbf3aafcd81d00ba94e8abf6868798c',1798364230008);
INSERT INTO "schema_migrations" VALUES(7,'account_policy','9414d58e5daa508d8ee7a3e409fe93001e08a5d270a5e9c953e07206b9429ea1',1798364230040);
INSERT INTO "schema_migrations" VALUES(8,'google_clients','e8fd83681b203a0a865e065152fc1cee2d61a845194b63225200c716a57c522d',1798364230056);
CREATE TABLE settings (
    section    TEXT PRIMARY KEY,
    value      TEXT NOT NULL CHECK (json_valid(value)),
    secret     BLOB,
    updated_at INTEGER NOT NULL
) STRICT;
CREATE TABLE user_identities (
    issuer     TEXT NOT NULL,
    subject    TEXT NOT NULL,
    user_id    TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (issuer, subject)
) STRICT;
CREATE TABLE user_recovery_codes (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    digest  BLOB NOT NULL,
    used_at INTEGER NOT NULL DEFAULT 0
) STRICT;
CREATE TABLE user_roles (
    user_id TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role    TEXT NOT NULL,
    PRIMARY KEY (user_id, role)
) STRICT;
INSERT INTO "user_roles" VALUES('usr_01mavdrwrtzpxkh8ne3cpykznf','admin');
INSERT INTO "user_roles" VALUES('usr_01mavdrxe9exnp0gxcr24aa30w','viewer');
CREATE TABLE users (
    id             TEXT PRIMARY KEY,
    username       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    display_name   TEXT NOT NULL DEFAULT '',
    password_hash  TEXT NOT NULL DEFAULT '',
    totp_secret    BLOB,
    totp_enabled   INTEGER NOT NULL DEFAULT 0 CHECK (totp_enabled IN (0, 1)),
    totp_last_step INTEGER NOT NULL DEFAULT 0,
    disabled       INTEGER NOT NULL DEFAULT 0 CHECK (disabled IN (0, 1)),
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
) STRICT;
INSERT INTO "users" VALUES('usr_01mavdrwrtzpxkh8ne3cpykznf','admin','','$argon2id$v=19$m=47104,t=1,p=1$ZMpGwu5xLutmI6c4gXZeRA$ess1JYO4MNPULLsd06QnIp0JTxfxH/7HIhSm9YKpRZA',NULL,0,0,0,1798364230426,1798364230426);
INSERT INTO "users" VALUES('usr_01mavdrxe9exnp0gxcr24aa30w','alice','Alice Example','$argon2id$v=19$m=47104,t=1,p=1$ewokM3DugmDPo1DNyxmf9Q$lbas8fp12AHOTi92NR8mkO0e/saXdArrfc9OehCR/nI',NULL,0,0,0,1798364231113,1798364231113);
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
CREATE INDEX auth_sessions_user ON auth_sessions (user_id, created_at);
CREATE INDEX auth_sessions_scope ON auth_sessions (scope) WHERE scope <> '';
CREATE INDEX auth_api_tokens_owner ON auth_api_tokens (owner_id, created_at);
CREATE INDEX auth_api_tokens_parent ON auth_api_tokens (parent_id);
CREATE INDEX auth_oidc_states_expires ON auth_oidc_states (expires_at);
CREATE INDEX mcp_auth_sessions_user ON mcp_auth_sessions (user_id, created_at);
CREATE INDEX mcp_auth_sessions_scope ON mcp_auth_sessions (scope) WHERE scope <> '';
CREATE INDEX mcp_auth_tokens_owner ON mcp_auth_tokens (owner_id, created_at);
CREATE INDEX mcp_auth_tokens_parent ON mcp_auth_tokens (parent_id);
CREATE INDEX mcp_auth_oidc_states_expires ON mcp_auth_oidc_states (expires_at);
CREATE INDEX event_outbox_pending ON event_outbox (created_at)
    WHERE published_at IS NULL AND dead_at IS NULL;
CREATE INDEX event_outbox_failing ON event_outbox (created_at)
    WHERE published_at IS NULL AND last_error <> '';
CREATE INDEX event_outbox_published ON event_outbox (published_at)
    WHERE published_at IS NOT NULL;
CREATE INDEX event_outbox_dead ON event_outbox (dead_at)
    WHERE dead_at IS NOT NULL;
CREATE INDEX event_outbox_settled ON event_outbox (COALESCE(published_at, dead_at))
    WHERE published_at IS NOT NULL OR dead_at IS NOT NULL;
CREATE INDEX user_identities_user ON user_identities (user_id);
CREATE INDEX user_recovery_codes_user ON user_recovery_codes (user_id);
CREATE INDEX calendar_events_object ON calendar_events (object_id);
CREATE INDEX calendar_events_range ON calendar_events (calendar_id, start_at);
CREATE INDEX calendar_occurrences_range ON calendar_occurrences (calendar_id, start_at, end_at);
CREATE INDEX calendar_occurrences_start ON calendar_occurrences (start_at);
CREATE INDEX idempotency_records_created ON idempotency_records (created_at);
CREATE INDEX proposals_status ON proposals (status, created_at);
CREATE INDEX proposals_calendar ON proposals (calendar_id, status);
CREATE INDEX proposals_event ON proposals (event_id);
CREATE INDEX proposals_client ON proposals (client_id, created_at);
CREATE INDEX proposal_history_proposal ON proposal_history (proposal_id, id);
CREATE INDEX change_executions_state ON change_executions (state);
CREATE INDEX change_executions_proposal ON change_executions (proposal_id);
CREATE INDEX webhook_deliveries_due ON webhook_deliveries (status, next_attempt_at);
CREATE INDEX webhook_deliveries_created ON webhook_deliveries (created_at);
CREATE INDEX notifications_due ON notifications (status, fire_at);
CREATE INDEX mcp_requests_client ON mcp_requests (client_id, at);
CREATE INDEX mcp_requests_at ON mcp_requests (at);
CREATE INDEX published_events_created ON published_events (created_at);
CREATE INDEX published_events_calendar ON published_events (calendar_id, created_at);
CREATE INDEX mcp_account_grants_account ON mcp_account_grants (account_id);
CREATE INDEX mcp_grants_calendar ON mcp_grants (calendar_id);
CREATE INDEX accounts_google_client ON accounts (google_client) WHERE google_client != '';
CREATE INDEX audit_events_at ON audit_events (at);
CREATE INDEX audit_events_action ON audit_events (action, seq);
CREATE INDEX audit_events_actor ON audit_events (actor_id, seq);
CREATE INDEX audit_events_target ON audit_events (target_kind, target_id, seq);
DELETE FROM "sqlite_sequence";
INSERT INTO "sqlite_sequence" VALUES('changes',3);
COMMIT;
