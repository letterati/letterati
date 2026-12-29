-- +goose Up

-- What the user wrote about themselves for everybody to read. Every agent has it in all of
-- its conversations, and may tell it to others.
ALTER TABLE persons ADD COLUMN bio text NOT NULL DEFAULT '' CHECK (bio = '' OR kind = 'user');
