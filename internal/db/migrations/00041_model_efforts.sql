-- +goose Up

-- How hard a model is asked to think, such as 'high'; empty for its own default, and
-- then nothing about it is sent. It belongs to the place in the list and not to the
-- model: the same one may have another effort in another list.
ALTER TABLE model_lists ADD COLUMN effort text NOT NULL DEFAULT '',
    ADD CONSTRAINT model_lists_effort_check CHECK (effort = '' OR place > 0 AND usage <> 'hearing');

-- +goose Down
ALTER TABLE model_lists DROP COLUMN effort;
