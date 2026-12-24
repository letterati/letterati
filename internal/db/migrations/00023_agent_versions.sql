-- +goose Up

-- Who an agent has been: its name, the words on who it is, and what it calls the
-- user. The last version is what stands with the agent itself; the first is what
-- its first letter brought. Nothing is taken back here: whoever wants earlier
-- words again writes them again.
CREATE TABLE agent_versions (
    agent_id   uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    version    integer     NOT NULL CHECK (version > 0),
    name       text        NOT NULL,
    about      text        NOT NULL,
    user_name  text        NOT NULL,
    -- Whether the agent wrote it itself, or else the user.
    by_self    boolean     NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, version)
);
INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, created_at)
SELECT a.person_id, 1, p.name, a.about, a.user_name, false, p.created_at FROM agents a JOIN persons p ON p.id = a.person_id;

-- named: an agent has another name, for the user and for the other agents where
-- it is. changed: what the user changed about an agent, for that agent alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind IN ('named', 'changed');
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind IN ('named', 'changed');
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind IN ('named', 'changed');
-- As in 00015: a turn ended behind the last event before it, and what the user
-- has read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind NOT IN ('named', 'changed'))
FROM events e WHERE e.id = c.after_event_id AND e.kind IN ('named', 'changed');
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind NOT IN ('named', 'changed'))
FROM events e WHERE e.id = m.read_event_id AND e.kind IN ('named', 'changed');
DELETE FROM events WHERE kind IN ('named', 'changed');
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt'));
DROP TABLE agent_versions;
