-- +goose Up

-- What the user calls an agent in mentions, in the address of its page and on the
-- machines where it runs commands. The core makes none up, so there may be none.
-- Which words are nobody's handle is checked where one is set (internal/agents).
ALTER TABLE agents ADD COLUMN handle text UNIQUE CHECK (handle ~ '^[a-z0-9-]{1,32}$');

-- Names are to be unique as well, letter case aside. That is checked wherever one is
-- written, and no index says it: there may be agents from before that have the same
-- one, and they keep it until somebody renames them.

-- program: a program in a Space told an agent something. It alone is told, and wakes.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'program';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'program';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'program';
-- As in 00015: a turn ended behind the last event before it, and what the user
-- has read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'program')
FROM events e WHERE e.id = c.after_event_id AND e.kind = 'program';
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'program')
FROM events e WHERE e.id = m.read_event_id AND e.kind = 'program';
DELETE FROM events WHERE kind = 'program';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced'));
ALTER TABLE agents DROP COLUMN handle;
