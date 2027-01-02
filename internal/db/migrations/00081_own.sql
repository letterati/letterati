-- +goose Up

-- What a new agent gets to work in is said with its first letter, every time: nothing,
-- unless the user chose something.
ALTER TABLE installation DROP COLUMN first_machine;
