-- +goose Up

-- The pictures that stand for the agents and for the user, in all their versions. The
-- last one is in use. To go back to an earlier one is a version of its own, with the
-- same file.
CREATE TABLE avatars (
    person_id     uuid        NOT NULL REFERENCES persons (id) ON DELETE CASCADE,
    version       integer     NOT NULL CHECK (version > 0),
    -- The square made of what was sent, which itself is not kept. NULL when there is
    -- none from this version on.
    file_id       uuid        REFERENCES files (id),
    -- Whether an agent changed its own itself, or else the user.
    by_self       boolean     NOT NULL,
    -- The version whose picture this one brings back; NULL when it brings a new one.
    restored_from integer     CHECK (restored_from < version),
    created_at    timestamptz NOT NULL,
    PRIMARY KEY (person_id, version),
    FOREIGN KEY (person_id, restored_from) REFERENCES avatars (person_id, version)
);

-- An account has the avatar of its agent, and avatar_file_id is the one the platform
-- was last given. When the two differ, the platform is still to be told, or did not
-- take it: avatar_problem is what it said then, which may be nothing, and NULL while
-- there is no such problem. While the agent has no avatar, the account keeps whatever
-- it has.
ALTER TABLE im_accounts ADD COLUMN avatar_file_id uuid REFERENCES files (id), ADD COLUMN avatar_problem text;

-- avatar: the user has changed an agent's avatar, or their own. It is for that agent
-- alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'terminal', 'profile', 'avatar'));
