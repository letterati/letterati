-- +goose Up

-- Whom the user speaks to in a room when they name nobody. It is NULL in a main
-- conversation and in a private chat, where there is only one, and in a room that
-- nobody ever came to.
-- Who it is follows from more than this row: internal/rooms has the one function
-- that says so.
ALTER TABLE conversations ADD COLUMN recipient_id uuid REFERENCES members (id) ON DELETE SET NULL;

-- Until now such words were for all agents, or beside a coding agent for whoever
-- of the two came first. It is the one who came first everywhere now, and the
-- agent where both came together; somebody who hears nothing for now only where
-- nobody else is.
UPDATE conversations c SET recipient_id = (
    SELECT m.id FROM members m
    LEFT JOIN persons p ON p.id = m.person_id
    LEFT JOIN agents a ON a.person_id = m.person_id
    LEFT JOIN coding_agents o ON o.id = m.coding_agent_id
    WHERE m.conversation_id = c.id AND m.left_at IS NULL AND p.kind IS DISTINCT FROM 'user'
    ORDER BY (a.dormant_since IS NOT NULL OR a.goodbye_at IS NOT NULL OR o.id IS NOT NULL AND o.space_id IS NULL), m.joined_at, p.created_at NULLS LAST, m.id
    LIMIT 1
)
WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id)
  AND NOT EXISTS (SELECT 1 FROM private_chats o WHERE o.conversation_id = c.id);

-- nudge: the user asks one member to look at what it has not seen. It alone is
-- told.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'nudge';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'nudge';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'nudge';
-- As in 00015: a turn ended behind the last event before it, and what the user
-- has read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'nudge')
FROM events e WHERE e.id = c.after_event_id AND e.kind = 'nudge';
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'nudge')
FROM events e WHERE e.id = m.read_event_id AND e.kind = 'nudge';
DELETE FROM events WHERE kind = 'nudge';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access'));
ALTER TABLE conversations DROP COLUMN recipient_id;
