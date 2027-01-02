-- +goose Up

-- A program of an agent's (run_js) that goes on after its call was answered, and whose end
-- the agent has not been told of. As with background_commands, whoever deletes the row tells
-- it, in the same transaction. The program itself is in the memory of the core: a row from
-- before the core started is of one that is over, and what it did by then is in the timeline.
CREATE TABLE background_programs (
    process_id text        PRIMARY KEY,
    -- The agent, in the conversation it ran the program in.
    member_id  uuid        NOT NULL REFERENCES members (id) ON DELETE CASCADE,
    -- The step that called run_js, and the place of the call in it.
    step       bigint      NOT NULL,
    place      integer     NOT NULL,
    -- The beginning of the program, for the agent to know it again.
    code       text        NOT NULL,
    started_at timestamptz NOT NULL
);

CREATE INDEX background_programs_member ON background_programs (member_id);

-- What a program called is looked up by the step that ran it, for the pages: it may come long
-- after that.
CREATE INDEX timeline_called ON timeline (agent_id, ((body->>'step')::bigint)) WHERE kind = 'called';
