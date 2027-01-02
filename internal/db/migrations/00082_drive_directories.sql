-- +goose Up

-- An agent has one Drive, in which a private chat or a group with people from outside has a
-- directory called by its id. So whose a file is can be read from its path, and nothing was
-- ever put into another one.
ALTER TABLE drive_files DROP COLUMN conversation_id;
ALTER TABLE drive_files ADD UNIQUE (agent_id, path);
