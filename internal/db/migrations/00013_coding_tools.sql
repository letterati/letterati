-- +goose Up

-- What the tools of a coding agent's room are called with. It is given to the
-- program that has them, in a file only the Space's user can read, and lets
-- whoever has it speak in this one room as this coding agent, and read it. That
-- is all, so it is not sealed. gen_random_uuid takes strong random numbers.
ALTER TABLE coding_agents ADD COLUMN credential uuid NOT NULL DEFAULT gen_random_uuid();

-- +goose Down

ALTER TABLE coding_agents DROP COLUMN credential;
