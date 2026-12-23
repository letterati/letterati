-- +goose Up

-- A model an agent has of its own for a use, in place of the one in usages.
-- Without a row that one applies, and so it does again when the provider is
-- disconnected.
CREATE TABLE agent_usages (
    agent_id uuid NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    usage    text NOT NULL,
    provider text NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text NOT NULL,
    PRIMARY KEY (agent_id, usage)
);

-- The last event a member has read; none until it has read one. Only the
-- user's is kept: what an agent has seen is on its timeline.
ALTER TABLE members ADD COLUMN read_event_id bigint REFERENCES events (id) ON DELETE SET NULL;

-- What was said before anybody kept count is not news.
UPDATE members m
SET read_event_id = (SELECT max(e.id) FROM events e WHERE e.conversation_id = m.conversation_id)
FROM persons p
WHERE p.id = m.person_id AND p.kind = 'user';

-- +goose Down
ALTER TABLE members DROP COLUMN read_event_id;
DROP TABLE agent_usages;
