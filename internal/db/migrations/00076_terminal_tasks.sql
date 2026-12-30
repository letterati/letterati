-- +goose Up

-- What runs in a terminal of a Space instead of a shell: "sign_in codex", for example, or
-- "install codex". Until now one could only be there to sign in, and it named the program.
ALTER TABLE terminals RENAME COLUMN signs_in TO task;
ALTER TABLE terminals RENAME CONSTRAINT terminals_signs_in TO terminals_task;
UPDATE terminals SET task = 'sign_in ' || task WHERE task IS NOT NULL;
