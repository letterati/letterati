-- +goose Up

-- What an agent saw in a context of what can change without it: a note, or a file of its
-- Drive, by the name that a call gives it, with the version it was and the step that saw it.
-- With it the agent is told, before its next step, that what stands before it is out of date.
ALTER TABLE contexts ADD COLUMN seen jsonb NOT NULL DEFAULT '{}';
