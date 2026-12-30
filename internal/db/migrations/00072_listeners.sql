-- +goose Up

-- What an agent listens for: whenever it happens, the agent is told of that where it set
-- this. Rules (wake_rules) say only how something wakes it that does so anyway.
CREATE TABLE listeners (
    agent_id        uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    -- Each agent counts its own from 1, and none is given twice.
    number          integer     NOT NULL CHECK (number > 0),
    -- The agent, in the conversation it set this in.
    member_id       uuid        NOT NULL REFERENCES members (id),
    event           text        NOT NULL CHECK (event IN ('message', 'reaction', 'coding_agent')),
    -- Where that has to happen; NULL for every conversation the agent is in.
    conversation_id uuid        REFERENCES conversations (id),
    -- Whether it is over once it has woken the agent.
    once            boolean     NOT NULL,
    text            text        NOT NULL CHECK (text <> ''),
    state           text        NOT NULL DEFAULT 'on' CHECK (state IN ('on', 'over', 'cancelled')),
    set_at          timestamptz NOT NULL,
    PRIMARY KEY (agent_id, number)
);
CREATE INDEX listeners_on ON listeners (event) WHERE state = 'on';

-- What agents wait for in rooms is listened for from now on, but for quiet, which could no
-- longer be waited for. The events of what came of it stay.
INSERT INTO listeners (agent_id, number, member_id, event, conversation_id, once, text, set_at)
SELECT agent_id, number, member_id, 'coding_agent', conversation_id, NOT every, text, set_at
FROM awaits WHERE state = 'waiting' AND quiet_seconds IS NULL;
DROP TABLE awaits;

-- None of these wakes an agent by a rule any more.
DELETE FROM wake_rules WHERE event IN ('await', 'reaction', 'group');

-- listener: something an agent listens for has happened. It is for that agent alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'listener', 'terminal', 'profile', 'avatar', 'invited', 'group', 'reaction', 'away'));

-- What happened that an agent was told of this for, as with a listener. How soon and how
-- often something may wake an agent goes by who is behind it, and not by how the agent
-- comes to know of it.
ALTER TABLE events ADD COLUMN because_of bigint REFERENCES events (id);
CREATE INDEX events_because_of ON events (because_of) WHERE because_of IS NOT NULL;

-- Where the user has bounded how often others may wake an agent: the agent, as a member of
-- the conversation in which somebody from outside is behind an event. NULL when nobody is.
-- +goose StatementBegin
CREATE FUNCTION counted_for(event bigint, member uuid) RETURNS uuid LANGUAGE sql STABLE AS $$
    SELECT t.id FROM events e
    JOIN events o ON o.id = COALESCE(e.because_of, e.id)
    JOIN members b ON b.id = o.author_id
    JOIN persons p ON p.id = b.person_id AND p.kind = 'external'
    JOIN members me ON me.id = member
    JOIN members t ON t.conversation_id = o.conversation_id AND t.person_id = me.person_id
    WHERE e.id = event
$$;
-- +goose StatementEnd
