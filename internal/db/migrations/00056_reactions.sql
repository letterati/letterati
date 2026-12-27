-- +goose Up

-- reaction: what whoever it is by has on a message from then on, all of it and not only
-- what changed. What is on a message now follows from the last one of each.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'terminal', 'profile', 'avatar', 'invited', 'group', 'reaction'));
CREATE INDEX events_reactions ON events (((payload #>> '{of,event}')::bigint), id) WHERE kind = 'reaction';

-- What is to be put on the message that reply_to names, in the place of what the account
-- has on it: empty to take that back. With it the row is a reaction, and has no text.
ALTER TABLE im_outgoing ADD COLUMN reaction text;
ALTER TABLE im_outgoing ADD CONSTRAINT im_outgoing_reaction CHECK (reaction IS NULL OR text = '' AND file_id IS NULL AND reply_to IS NOT NULL);
