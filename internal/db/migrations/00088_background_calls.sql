-- +goose Up

-- Any call of an agent's goes on in the background now once the agent is to look at something
-- else, and not only a program (run_js). Which call it is the step says, so the beginning of a
-- program need not be written down beside that.
ALTER TABLE background_programs RENAME TO background_calls;
ALTER TABLE background_calls DROP COLUMN code;
ALTER INDEX background_programs_member RENAME TO background_calls_member;
