-- +goose Up

-- What the user says of themselves is persons.name and where they live, as the IANA name
-- of its time zone. Until they have said that, times go by the zone they were last in.
ALTER TABLE persons ADD COLUMN home_time_zone text CHECK (home_time_zone IS NULL OR kind = 'user' AND home_time_zone <> '');

-- The name has followed what the agents call the user, which they can change themselves.
-- From now on it is the user's alone: what they signed the first of their letters with,
-- until they write another.
UPDATE persons SET name = COALESCE((
    SELECT v.user_name FROM agent_versions v JOIN persons a ON a.id = v.agent_id
    WHERE v.version = 1 AND v.user_name <> '' ORDER BY a.created_at, a.id LIMIT 1
), '') WHERE kind = 'user';

-- The version that one was taken from, where the user or the agent wanted that back.
ALTER TABLE agent_versions ADD COLUMN restored_version integer CHECK (restored_version > 0 AND restored_version < version);

-- profile: what the user changed about themselves. Each agent is told of it on its own.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'terminal', 'profile'));
