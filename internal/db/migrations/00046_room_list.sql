-- +goose Up

-- The user keeps a room at the top of the list, on every device. An archived one is on
-- no list, and is not pinned again when it comes back.
ALTER TABLE conversations ADD COLUMN pinned boolean NOT NULL DEFAULT false;
ALTER TABLE conversations ADD CONSTRAINT conversations_pinned_in_list CHECK (NOT pinned OR archived_at IS NULL);

-- How many commands go on that the coding agent left in the background. Their steps are
-- over as soon as it does not wait for them, so nothing else tells.
ALTER TABLE coding_agents ADD COLUMN background_commands integer NOT NULL DEFAULT 0;
