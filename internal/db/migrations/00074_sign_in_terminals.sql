-- +goose Up

-- The terminals in which the user signs in with a coding agent's program: each Space has
-- one for each program besides its own, which goes once somebody is signed in.
ALTER TABLE terminals
    ADD COLUMN signs_in text,
    ADD CONSTRAINT terminals_signs_in CHECK (signs_in IS NULL OR conversation_id IS NULL);
DROP INDEX terminals_own;
CREATE UNIQUE INDEX terminals_own ON terminals (space_id, COALESCE(signs_in, '')) WHERE conversation_id IS NULL;
