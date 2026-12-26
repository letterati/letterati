-- +goose Up

-- What goes on beside the turns of a coding agent, or after them: its subagents, and
-- the commands that it does not wait for. There is a row for each for as long as it
-- does. Its step does not say so: that of a command is over as soon as nobody waits.
CREATE TABLE coding_tasks (
    step_id         bigint      PRIMARY KEY REFERENCES coding_steps (id),
    coding_agent_id uuid        NOT NULL REFERENCES coding_agents (id),
    -- There is a way to end this one alone.
    can_end         boolean     NOT NULL,
    -- Since when the user wants it ended. Whoever looks after the coding agent sees to
    -- it, and takes this away when it cannot be done, which resisted says then.
    ending_at       timestamptz,
    resisted        boolean     NOT NULL DEFAULT false
);
CREATE INDEX coding_tasks_coding_agent ON coding_tasks (coding_agent_id);

-- It counted some of them. What goes on now is written down anew when somebody looks
-- after the coding agent the next time.
ALTER TABLE coding_agents DROP COLUMN background_commands;

-- How long the conversation of a coding agent is for its model, in tokens; what the
-- model can take; and where the program makes the conversation shorter by itself. 0 is
-- not known, as the first is right after that was done.
ALTER TABLE coding_agents
    ADD COLUMN context_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN context_window bigint NOT NULL DEFAULT 0,
    ADD COLUMN context_limit  bigint NOT NULL DEFAULT 0;

-- What it asked is shown beside its room, the latest first.
CREATE INDEX coding_requests_asked ON coding_requests (coding_agent_id, asked_at DESC, id DESC);
