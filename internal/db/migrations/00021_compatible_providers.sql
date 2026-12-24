-- +goose Up

-- A provider may be any server that speaks as OpenAI does. There may be several,
-- so the user names them, and nobody but the user knows how much their models
-- take.
ALTER TABLE providers
    ADD COLUMN name text NOT NULL DEFAULT '',
    -- In tokens; 0 when it was not said.
    ADD COLUMN context_length integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE providers DROP COLUMN name, DROP COLUMN context_length;
