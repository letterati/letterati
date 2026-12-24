-- +goose Up

-- The platform on which an agent writes to the user of its own accord; empty
-- for the one they spoke on last. It stays when the agent has nobody paired
-- there any more, and counts again once it does: until then the user is told
-- that the one they chose is gone.
ALTER TABLE agents ADD COLUMN im_platform text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agents DROP COLUMN im_platform;
