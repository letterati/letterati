-- +goose Up

-- called: what came of a call that a program of the agent's made (run_js). It is no part of a
-- context: the agent sees what its program makes of it.
ALTER TABLE timeline DROP CONSTRAINT timeline_kind_check;
ALTER TABLE timeline ADD CONSTRAINT timeline_kind_check
    CHECK (kind IN ('heard', 'said', 'step', 'result', 'note', 'summary', 'called'));
