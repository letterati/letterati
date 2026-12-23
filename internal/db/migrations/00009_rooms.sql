-- +goose Up

-- A room is a conversation that is no agent's main one. What it may be made
-- of is a rule of internal/rooms, not of the schema: there may be other
-- people in it one day, and members that are not persons.
ALTER TABLE conversations
    -- What a room is about, on one line; empty for a main conversation.
    ADD COLUMN topic       text NOT NULL DEFAULT '',
    -- Off the list, until the user says something there again.
    ADD COLUMN archived_at timestamptz,
    -- Since when nobody wakes there, until the user says something again.
    ADD COLUMN stopped_at  timestamptz;

-- One that comes back is the same member as before, with what it was shown.
DROP INDEX members_present;
CREATE UNIQUE INDEX members_once ON members (conversation_id, person_id);

-- Why an agent cannot go on is a matter of the conversation it could not go on
-- in: it may be awake in several, and tries again in each on its own.
ALTER TABLE members ADD COLUMN problem jsonb;
UPDATE members m SET problem = a.problem
FROM agents a
WHERE m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id;
ALTER TABLE agents DROP COLUMN problem;

-- The room as it was when the context began: what it is about and who is
-- there. What changes comes as events, so the beginning of every request stays
-- the same, as with the list. Empty for a main conversation.
ALTER TABLE contexts ADD COLUMN room text NOT NULL DEFAULT '';

-- joined, left, removed, renamed, stopped: what becomes of a room, told to
-- those who are there. pass: what an agent tells itself from a room in its
-- main conversation, or the other way round; it belongs to the room.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'left', 'removed', 'renamed', 'stopped', 'pass'));

-- +goose Down

-- The rooms go, with all that happened there.
CREATE TEMPORARY TABLE rooms_gone ON COMMIT DROP AS
    SELECT c.id FROM conversations c
    WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id);
CREATE TEMPORARY TABLE entries_gone ON COMMIT DROP AS
    SELECT t.agent_id, t.seq FROM timeline t
    LEFT JOIN events e ON e.id = t.event_id
    JOIN contexts x ON x.id = t.context_id
    JOIN members m ON m.id = x.member_id
    WHERE m.conversation_id IN (SELECT id FROM rooms_gone) OR e.conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM context_items i USING entries_gone g WHERE g.agent_id = i.agent_id AND g.seq = i.seq;
DELETE FROM timeline t USING entries_gone g WHERE g.agent_id = t.agent_id AND g.seq = t.seq;
DELETE FROM contexts x USING members m WHERE m.id = x.member_id AND m.conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM wakes w USING members m WHERE m.id = w.member_id AND m.conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM events WHERE conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM members WHERE conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM conversations WHERE id IN (SELECT id FROM rooms_gone);

ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check CHECK (kind IN ('letter', 'message', 'nap'));
ALTER TABLE contexts DROP COLUMN room;
ALTER TABLE agents ADD COLUMN problem jsonb;
UPDATE agents a SET problem = m.problem
FROM members m
WHERE m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id;
ALTER TABLE members DROP COLUMN problem;
DROP INDEX members_once;
CREATE UNIQUE INDEX members_present ON members (conversation_id, person_id) WHERE left_at IS NULL;
ALTER TABLE conversations DROP COLUMN stopped_at, DROP COLUMN archived_at, DROP COLUMN topic;
