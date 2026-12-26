-- +goose Up

-- The conversation in which an agent opened a room: what comes of the room is told there.
-- Nothing where the user opened it, or where that conversation is gone.
ALTER TABLE conversations ADD COLUMN opened_from uuid REFERENCES conversations (id) ON DELETE SET NULL;

-- Until now agents could open rooms in their main conversations alone.
UPDATE conversations v SET opened_from = a.main_conversation_id
FROM events e JOIN agents a ON e.request_id LIKE 'open:' || a.person_id || ':%'
WHERE e.conversation_id = v.id;
