-- +goose Up

-- Whether something the user said went into the turn, or into the one before when
-- the coding agent began this one by itself. Then the user waits for its end, and
-- is told of it with a sound. It is known once the turn has ended.
ALTER TABLE coding_turns ADD COLUMN asked_by_user boolean NOT NULL DEFAULT false;

-- Whether one is still at work is looked up whenever anything happens.
CREATE INDEX coding_steps_running ON coding_steps (turn_id) WHERE state = 'running';

-- Whether the coding agents of a vendor bring along in a Space what is connected to
-- the account they are signed in with, such as GitHub or Google Drive. config leaves
-- it to the vendor's configuration there. NULL is that the user has not chosen.
ALTER TABLE spaces
    ADD COLUMN codex_connectors text CHECK (codex_connectors IN ('config', 'on', 'off')),
    ADD COLUMN claude_connectors text CHECK (claude_connectors IN ('config', 'on', 'off'));

-- What holds in a Space. Where an agent is alone, coding agents ask nobody before they
-- use a tool, and could change what is in the user's accounts without the user knowing
-- of it: there they have none unless the user chose so.
-- +goose StatementBegin
CREATE FUNCTION coding_connectors(space uuid, vendor text) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT COALESCE(CASE vendor WHEN 'codex' THEN s.codex_connectors WHEN 'claude' THEN s.claude_connectors END,
        CASE WHEN EXISTS (SELECT FROM space_grants g WHERE g.space_id = s.id AND g.mode = 'exclusive') THEN 'off' ELSE 'config' END)
    FROM spaces s WHERE s.id = space
$$;
-- +goose StatementEnd
