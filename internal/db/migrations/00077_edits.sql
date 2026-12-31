-- +goose Up

-- edited: what a message says from then on, after whoever sent it changed it on a platform.
-- What an agent was told of stays as it is, since a context must not read otherwise later.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'listener', 'terminal', 'profile', 'avatar', 'invited', 'group', 'reaction', 'away', 'edited'));
CREATE INDEX events_edits ON events (((payload #>> '{of,event}')::bigint), id) WHERE kind = 'edited';
