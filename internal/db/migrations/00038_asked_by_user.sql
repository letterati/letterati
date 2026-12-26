-- +goose Up

-- Whether something the user said went into the turn, or into the one before when
-- the coding agent began this one by itself. Then the user waits for its end, and
-- is told of it with a sound. It is known once the turn has ended.
ALTER TABLE coding_turns ADD COLUMN asked_by_user boolean NOT NULL DEFAULT false;

-- Whether one is still at work is looked up whenever anything happens.
CREATE INDEX coding_steps_running ON coding_steps (turn_id) WHERE state = 'running';

-- +goose Down
DROP INDEX coding_steps_running;
ALTER TABLE coding_turns DROP COLUMN asked_by_user;
