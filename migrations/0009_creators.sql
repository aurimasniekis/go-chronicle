-- The account that created an MCP client or a webhook: both are turned off when
-- that account is disabled or deleted. '' when it is not known, or no person
-- created it. No foreign key: the ID stays after the account is deleted.
ALTER TABLE mcp_clients ADD COLUMN created_by TEXT NOT NULL DEFAULT '';
ALTER TABLE webhooks ADD COLUMN created_by TEXT NOT NULL DEFAULT '';

-- Existing rows take their creator from the audit log, where the one entry
-- about their creation names a person. An API token's entry names its owner.
-- An entry that retention has removed leaves the creator unknown.
UPDATE mcp_clients SET created_by = coalesce((SELECT max(e.actor_id) FROM audit_events e
    WHERE e.target_kind = 'mcp_client' AND e.target_id = mcp_clients.id AND e.action = 'mcp_client.create' AND e.outcome = 'success'
    HAVING count(*) = 1 AND max(e.actor_kind) = 'user'), '');
UPDATE webhooks SET created_by = coalesce((SELECT max(e.actor_id) FROM audit_events e
    WHERE e.target_kind = 'webhook' AND e.target_id = webhooks.id AND e.action = 'webhook.create' AND e.outcome = 'success'
    HAVING count(*) = 1 AND max(e.actor_kind) = 'user'), '');
