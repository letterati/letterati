-- +goose Up

-- The models that are asked, in this order, when the one for 'chat' cannot be. What
-- is said to an agent goes to their providers then, so only the user puts one here.
CREATE TABLE backups (
    -- Whose list it stands in; none for the list of all who have none of their own.
    agent_id uuid    REFERENCES agents (person_id) ON DELETE CASCADE,
    place    integer NOT NULL,
    provider text    NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text    NOT NULL,
    UNIQUE NULLS NOT DISTINCT (agent_id, provider, model)
);

-- A list of its own may be empty, and then the agent has no backup.
ALTER TABLE agents ADD COLUMN own_backups boolean NOT NULL DEFAULT false;

-- What the user should know while an agent goes on: that its model needs them, and
-- which one answers in its place. None while nothing of that kind is known.
ALTER TABLE members ADD COLUMN stand_in jsonb;

-- +goose Down
ALTER TABLE members DROP COLUMN stand_in;
ALTER TABLE agents DROP COLUMN own_backups;
DROP TABLE backups;
