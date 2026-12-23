-- +goose Up

-- A program such as Codex or Claude Code that works in a Space and takes part
-- in one room. It is not a person: it has no memory, no conversation of its
-- own and no first letter, and it is there because somebody brought it.
CREATE TABLE coding_agents (
    id          uuid        PRIMARY KEY,
    vendor      text        NOT NULL CHECK (vendor IN ('codex', 'claude')),
    -- Where it works, for good: what was said and done refers to it. None once
    -- the Space is deleted; the room can still be read then, and its name is
    -- kept for that.
    space_id    uuid        REFERENCES spaces (id) ON DELETE SET NULL,
    space_name  text        NOT NULL,
    directory   text        NOT NULL,
    -- Empty for what its own configuration on that machine says.
    model       text        NOT NULL,
    effort      text        NOT NULL,
    -- config: it asks for approval as its own configuration says. open: it
    -- never asks, and nothing holds it back.
    permission  text        NOT NULL CHECK (permission IN ('config', 'open')),
    -- The language of what the core tells it.
    language    text        NOT NULL,
    -- What was approved for all of the room, in the vendor's own words. Given
    -- back to it with every process, and written into no file of the user's.
    grants      jsonb       NOT NULL DEFAULT '[]',
    -- The vendor's name for the conversation it keeps on that machine; empty
    -- before the first.
    session_id  text        NOT NULL DEFAULT '',
    -- The process that has the session open, by its id in the Space; empty when
    -- none does. offset is how much of its output has been dealt with, and
    -- state what internal/codingagent knows of it at that point. They change
    -- together with everything that output led to, so that each line counts
    -- once whenever the core is killed.
    process_id  text        NOT NULL DEFAULT '',
    read_offset bigint      NOT NULL DEFAULT 0,
    state       jsonb       NOT NULL DEFAULT '{}',
    -- Why it cannot go on, while that lasts.
    problem     jsonb,
    -- Since when the user wants it to stop; none once it has. The room may go
    -- on before that, so that its stopped_at cannot say it.
    stopping_at timestamptz,
    -- A higher number of coding_revision whenever something of it changed.
    revision    bigint      NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL
);
CREATE INDEX coding_agents_space ON coding_agents (space_id);

-- A process of the user's own there, such as a coding agent's: agent_id is
-- empty, and still nobody is gone.
ALTER TABLE space_processes ADD COLUMN by_user boolean NOT NULL DEFAULT false;
ALTER TABLE space_processes ADD CONSTRAINT space_processes_whose CHECK (NOT by_user OR agent_id IS NULL);

-- A member is a person or a coding agent.
ALTER TABLE members ALTER COLUMN person_id DROP NOT NULL;
ALTER TABLE members ADD COLUMN coding_agent_id uuid UNIQUE REFERENCES coding_agents (id);
ALTER TABLE members ADD CONSTRAINT members_somebody CHECK ((person_id IS NULL) <> (coding_agent_id IS NULL));

-- What it does from when it is spoken to, or begins by itself, until it rests.
CREATE TABLE coding_turns (
    id              uuid        PRIMARY KEY,
    coding_agent_id uuid        NOT NULL REFERENCES coding_agents (id),
    model           text        NOT NULL,
    effort          text        NOT NULL,
    permission      text        NOT NULL,
    state           text        NOT NULL CHECK (state IN ('running', 'done', 'stopped', 'failed')),
    -- Why it failed.
    problem         jsonb,
    started_at      timestamptz NOT NULL,
    ended_at        timestamptz,
    -- The last event of the room when it ended: it is shown behind that one,
    -- and before what it said at its end.
    after_event_id  bigint      REFERENCES events (id),
    CHECK ((state = 'running') = (ended_at IS NULL))
);
CREATE INDEX coding_turns_agent ON coding_turns (coding_agent_id, started_at);
CREATE UNIQUE INDEX coding_turns_running ON coding_turns (coding_agent_id) WHERE state = 'running';

-- Counts every change to a turn, a step or a request, for pages that follow
-- them. Whoever takes a number holds the row in coding_agents, so that those of
-- one coding agent become visible in order.
CREATE SEQUENCE coding_revision;

-- One thing it did in a turn: a command, a change to files, a thought.
CREATE TABLE coding_steps (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    turn_id    uuid        NOT NULL REFERENCES coding_turns (id),
    -- The vendor's name for it.
    key        text        NOT NULL,
    -- The step that is the subagent which did it; empty for its own.
    parent     text        NOT NULL,
    kind       text        NOT NULL,
    state      text        NOT NULL CHECK (state IN ('running', 'done', 'failed', 'stopped', 'unanswered')),
    -- internal/codingagent/driver.Step, and what of it is shown in a list.
    body       jsonb       NOT NULL,
    brief      jsonb       NOT NULL,
    started_at timestamptz NOT NULL,
    ended_at   timestamptz,
    revision   bigint      NOT NULL DEFAULT nextval('coding_revision'),
    UNIQUE (turn_id, key)
);
CREATE INDEX coding_steps_revision ON coding_steps (turn_id, revision);

-- Something it asks the user to approve. It waits for as long as it takes.
CREATE TABLE coding_requests (
    id              uuid        PRIMARY KEY,
    coding_agent_id uuid        NOT NULL REFERENCES coding_agents (id),
    turn_id         uuid        REFERENCES coding_turns (id),
    -- internal/codingagent/driver.Request.
    body            jsonb       NOT NULL,
    -- gone: it does not ask any more, because it was stopped or has ended.
    state           text        NOT NULL DEFAULT 'waiting'
        CHECK (state IN ('waiting', 'approved', 'approved_room', 'denied', 'gone')),
    -- What the user said to a refusal.
    reason          text        NOT NULL DEFAULT '',
    asked_at        timestamptz NOT NULL,
    answered_at     timestamptz
);
CREATE INDEX coding_requests_waiting ON coding_requests (coding_agent_id) WHERE state = 'waiting';
CREATE INDEX coding_requests_turn ON coding_requests (turn_id);

-- +goose Down

-- The rooms with coding agents go, with all that happened there. No agent was
-- in one, so nothing an agent went through refers to them.
CREATE TEMPORARY TABLE rooms_gone ON COMMIT DROP AS
    SELECT conversation_id AS id FROM members WHERE coding_agent_id IS NOT NULL;
DROP TABLE coding_requests;
DROP TABLE coding_steps;
DROP SEQUENCE coding_revision;
DROP TABLE coding_turns;
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM events WHERE conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM members WHERE conversation_id IN (SELECT id FROM rooms_gone);
DELETE FROM conversations WHERE id IN (SELECT id FROM rooms_gone);
ALTER TABLE members DROP CONSTRAINT members_somebody;
ALTER TABLE members DROP COLUMN coding_agent_id;
ALTER TABLE members ALTER COLUMN person_id SET NOT NULL;
-- What they left running has nobody now, and is ended as an agent's is that is
-- gone.
ALTER TABLE space_processes DROP CONSTRAINT space_processes_whose;
ALTER TABLE space_processes DROP COLUMN by_user;
DROP TABLE coding_agents;
