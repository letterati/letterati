-- +goose Up

-- Whether the user lets an agent see the rooms that they have with a coding agent alone,
-- and join them.
ALTER TABLE agents ADD COLUMN sees_agentless_rooms boolean NOT NULL DEFAULT false;
