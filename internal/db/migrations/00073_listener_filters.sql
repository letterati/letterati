-- +goose Up

-- What an agent wrote to say which of the things it listens for wake it, as a function in
-- JavaScript (internal/filter); NULL when all of them do.
ALTER TABLE listeners ADD COLUMN filter text CHECK (filter <> '');
