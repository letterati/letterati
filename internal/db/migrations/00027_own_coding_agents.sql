-- +goose Up
ALTER TABLE coding_agents
    -- Whether an agent put it into its own Space, for good: then it works there
    -- for as long as that agent has the Space to itself and is in the room.
    -- Every other one works where no agent has the Space to itself.
    ADD COLUMN own boolean NOT NULL DEFAULT false,
    -- How its program stood there when it came. The pages may not ask the machine
    -- of an agent's own Space, and offer the models by this. None for the others.
    ADD COLUMN standing jsonb,
    ADD CONSTRAINT coding_agents_own CHECK (own = (standing IS NOT NULL));

-- Why a coding agent cannot work where it is, or nothing when it can. All that
-- goes by it asks here, so that nobody gives another answer.
-- +goose StatementBegin
CREATE FUNCTION coding_shut(id uuid) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT CASE
        -- The Space was deleted.
        WHEN c.space_id IS NULL THEN 'gone'
        -- An agent has the Space to itself, and it is not that agent's.
        WHEN NOT c.own AND h.agent_id IS NOT NULL THEN 'exclusive'
        WHEN NOT c.own THEN ''
        -- It was taken back from the agent, or is shared now.
        WHEN h.agent_id IS NULL THEN 'taken'
        -- The agent whose Space it is was taken out of the room, or the user has
        -- parted from it.
        WHEN h.dormant_since IS NOT NULL OR NOT EXISTS (
            SELECT FROM members m JOIN members o ON o.conversation_id = m.conversation_id
            WHERE m.coding_agent_id = c.id AND o.person_id = h.agent_id AND o.left_at IS NULL
        ) THEN 'left'
        ELSE ''
    END
    FROM coding_agents c
    LEFT JOIN LATERAL (
        SELECT g.agent_id, a.dormant_since FROM space_grants g JOIN agents a ON a.person_id = g.agent_id
        WHERE g.space_id = c.space_id AND g.mode = 'exclusive'
    ) h ON true
    WHERE c.id = coding_shut.id
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION coding_shut;
-- A core from before works in no Space that an agent has to itself, and once the
-- Space is shared nobody may be let free there without the user.
UPDATE coding_agents SET permission = 'config' WHERE own;
ALTER TABLE coding_agents DROP COLUMN own, DROP COLUMN standing;
