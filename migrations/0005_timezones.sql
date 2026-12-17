-- A calendar's time zone has two sources: the provider's (calendars.timezone,
-- rewritten whenever the provider is read) and an administrator's override,
-- which the provider never touches. The effective zone is the override when
-- set. Overrides set before this column existed were stored in
-- calendars.timezone and cannot be told apart, so they become the provider's
-- value until the next discovery.
--
-- Note on 0002: new calendars are synchronized (sync_enabled defaults to 1
-- on discovery), hidden from MCP and unpublished; the comment there predates
-- that.
ALTER TABLE calendars ADD COLUMN timezone_override TEXT NOT NULL DEFAULT '';

-- Never used: idempotency lives in idempotency_records (0003), accounts sync
-- on the global interval, and OAuth reconnects match the Google identity.
DROP INDEX idempotency_keys_created;
DROP TABLE idempotency_keys;
ALTER TABLE accounts DROP COLUMN sync_interval_s;
ALTER TABLE oauth_states DROP COLUMN account_id;
