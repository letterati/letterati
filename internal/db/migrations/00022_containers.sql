-- +goose Up

-- A Space can be a container on the Docker of the machine Letterati runs on. It
-- is made and kept from here on: the row says what is to be there, and
-- internal/space sees to it, however often it is broken off.
ALTER TABLE spaces DROP CONSTRAINT spaces_kind_check;
ALTER TABLE spaces ADD CONSTRAINT spaces_kind_check CHECK (kind IN ('ssh', 'container'));
-- Nobody logs in to one, so there is no key. What config has for this kind is
-- the container that was last seen, that it is to be made anew, and with whose
-- first letter it came.
ALTER TABLE spaces ALTER COLUMN private_key DROP NOT NULL;
ALTER TABLE spaces ADD CONSTRAINT spaces_private_key_check CHECK ((kind = 'ssh') = (private_key IS NOT NULL));

-- The containers of deleted Spaces that are still to be taken away, with all
-- that is in them. The row goes when that is done. Nothing else is ever taken
-- away: a container that no table knows may belong to another copy of the
-- database.
CREATE TABLE leaving_containers (
    space_id uuid        PRIMARY KEY,
    since    timestamptz NOT NULL
);

-- rebuilt: a Space's container is a new one. It is for each agent that has the
-- Space alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt'));

-- +goose Down
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'rebuilt';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'rebuilt';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'rebuilt';
DELETE FROM events WHERE kind = 'rebuilt';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im'));
DROP TABLE leaving_containers;
-- A core from before knows no such Space. The containers stay, with their homes.
UPDATE coding_agents c SET space_name = s.name FROM spaces s WHERE s.kind = 'container' AND c.space_id = s.id;
DELETE FROM spaces WHERE kind = 'container';
ALTER TABLE spaces DROP CONSTRAINT spaces_private_key_check;
ALTER TABLE spaces ALTER COLUMN private_key SET NOT NULL;
ALTER TABLE spaces DROP CONSTRAINT spaces_kind_check;
ALTER TABLE spaces ADD CONSTRAINT spaces_kind_check CHECK (kind IN ('ssh'));
