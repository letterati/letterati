-- +goose Up

-- Where a room works: a directory in a Space. It is the room's own, and stays when
-- the coding agent that it came with is taken out. An empty directory means that it
-- was never set. It is set once, for what was said and done there refers to it; only
-- where the Space was deleted since, which leaves its name here, may it be set anew.
ALTER TABLE conversations
    ADD COLUMN space_id uuid REFERENCES spaces (id) ON DELETE SET NULL,
    ADD COLUMN space_name text NOT NULL DEFAULT '',
    ADD COLUMN directory text NOT NULL DEFAULT '',
    ADD CONSTRAINT conversations_place CHECK (directory <> '' OR space_id IS NULL);
CREATE INDEX conversations_space ON conversations (space_id);

-- coding_agents has where each one works, which its process, its session and the
-- paths of its steps refer to. That is the place of its room when it came, and it
-- was the only thing that said so until now.
UPDATE conversations v SET space_id = c.space_id, space_name = COALESCE(s.name, c.space_name), directory = c.directory
FROM members m JOIN coding_agents c ON c.id = m.coding_agent_id LEFT JOIN spaces s ON s.id = c.space_id
WHERE m.conversation_id = v.id;

-- A coding agent that was taken out of its room never works again. Everything it can
-- reach, there and here, asks this function.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION coding_shut(id uuid) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN EXISTS (SELECT FROM members m WHERE m.coding_agent_id = c.id AND m.left_at IS NOT NULL) THEN 'removed'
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
