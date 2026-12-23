-- +goose Up

-- What agents did in a Space, for the user to look at: every command, and
-- every change to a file. The row comes before the deed, a command's in the
-- transaction that writes the command down, so that nothing is done without
-- one. It stays when the Space is taken back, and goes with the Space.
CREATE TABLE space_log (
    -- The order in which it was begun, as the core wrote it down.
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    space_id   uuid        NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    agent_id   uuid        NOT NULL REFERENCES agents (person_id),
    -- The agent, in the conversation it did it from.
    member_id  uuid        NOT NULL REFERENCES members (id),
    -- What the call is known by; for a command, the id of its process.
    call_id    text        NOT NULL,
    kind       text        NOT NULL CHECK (kind IN ('command', 'create', 'change')),
    -- The command or the path; of a long one the beginning, and cut says so.
    what       text        NOT NULL,
    cut        boolean     NOT NULL,
    -- As the agent gave it; empty for the home directory.
    directory  text        NOT NULL,
    -- That the call gave the command some input. Not which: it may be a
    -- password.
    input      boolean     NOT NULL,
    -- running: begun, and nothing is known of its end. done: a file is
    -- written. failed: a command never ran, or a file is as it was. unknown:
    -- nobody can say any more what became of it. The others are how a command
    -- ended.
    state      text        NOT NULL DEFAULT 'running'
        CHECK (state IN ('running', 'done', 'exited', 'stopped', 'timed_out', 'failed', 'unknown')),
    exit_code  integer     NOT NULL DEFAULT 0,
    -- What the machine said about a failure.
    reason     text        NOT NULL DEFAULT '',
    -- The end of what a command printed; output_cut says that there was more.
    output     text        NOT NULL DEFAULT '',
    output_cut boolean     NOT NULL DEFAULT false,
    started_at timestamptz NOT NULL,
    -- None while it runs, nor when nobody knows.
    ended_at   timestamptz,
    CHECK ((ended_at IS NULL) = (state IN ('running', 'unknown')))
);
CREATE INDEX space_log_space ON space_log (space_id, id);
CREATE INDEX space_log_agent ON space_log (space_id, agent_id, id);
-- An id is short, and only has to differ from those that are still used.
CREATE UNIQUE INDEX space_log_running ON space_log (space_id, call_id) WHERE state = 'running';

-- +goose Down
DROP TABLE space_log;
