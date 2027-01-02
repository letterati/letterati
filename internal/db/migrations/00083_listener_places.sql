-- +goose Up

-- The kind of places that something an agent listens for has to happen in, called as in
-- wake_rules: all rooms, all private chats or all groups, those it comes into later among them.
-- Empty for one conversation alone, and for all there are.
ALTER TABLE listeners ADD COLUMN place text NOT NULL DEFAULT '' CHECK (place IN ('', 'rooms', 'private', 'groups'));
ALTER TABLE listeners ADD CONSTRAINT listeners_one_place CHECK (place = '' OR conversation_id IS NULL);
