-- The MCP client that created an event through Chronicle, '' when none did or
-- it is not known. Unlike origin, which is the last change Chronicle wrote, it
-- stays when others change the event. The row of a series holds it for all
-- occurrences. No foreign key: the ID stays after the client is deleted.
ALTER TABLE calendar_events ADD COLUMN owner TEXT NOT NULL DEFAULT '';

-- Existing events take it from the applied create that made them: from its
-- proposal, or from the record of its execution, which stays when retention
-- removes the proposal. The copy of a move and the new part of a divided
-- series follow the event they came from, whoever asked for the change. An
-- event that nothing proves to be a client's belongs to nobody. CROSS JOIN and
-- +p.status make SQLite find these proposals by event, not by status.
WITH RECURSIVE owned (event_id, client_id) AS (
    SELECT result_event_id, client_id FROM proposals
        WHERE operation = 'create' AND status = 'applied' AND result_event_id <> '' AND client_id <> ''
    UNION
    SELECT result ->> '$.event_id', client_id FROM change_executions
        WHERE operation = 'create' AND state = 'succeeded' AND result ->> '$.event_id' <> '' AND client_id <> ''
    UNION
    SELECT p.result_event_id, o.client_id FROM owned o CROSS JOIN proposals p ON p.event_id = o.event_id
        WHERE +p.status = 'applied' AND p.result_event_id NOT IN ('', p.event_id)
        AND (p.operation = 'move' OR p.operation IN ('update', 'respond') AND p.scope = 'this_and_future')
)
UPDATE calendar_events SET owner = o.client_id
    FROM (SELECT event_id, max(client_id) AS client_id FROM owned GROUP BY event_id HAVING count(*) = 1) o
    WHERE calendar_events.id = o.event_id AND calendar_events.recurrence_id = '';
