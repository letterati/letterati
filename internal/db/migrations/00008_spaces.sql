-- +goose Up

-- A machine on which agents run programs, as the user connected it. What
-- runs there is kept there, not here.
CREATE TABLE spaces (
    id          uuid        PRIMARY KEY,
    name        text        NOT NULL,
    -- How to get in.
    kind        text        NOT NULL CHECK (kind IN ('ssh')),
    enabled     boolean     NOT NULL DEFAULT true,
    -- What the kind needs: for ssh the host, port, user, public key and,
    -- once the user has confirmed it, the host's key.
    config      jsonb       NOT NULL,
    -- Sealed by internal/vault under 'space:' and the id.
    private_key bytea       NOT NULL,
    created_at  timestamptz NOT NULL
);
CREATE UNIQUE INDEX spaces_name ON spaces (lower(name));

-- Which agent may use which Space. To be alone with one is more than an index
-- can check: internal/space does, with the row in spaces locked.
CREATE TABLE space_grants (
    space_id   uuid        NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    agent_id   uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    -- exclusive: the agent's own place, nobody else's. authorized: the
    -- user's machine, on which it is a guest, and maybe not the only one.
    mode       text        NOT NULL CHECK (mode IN ('exclusive', 'authorized')),
    -- What the user said when giving it.
    note       text        NOT NULL CHECK (char_length(note) <= 1000),
    -- The one of its own an agent works in unless it says otherwise.
    main       boolean     NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (space_id, agent_id),
    CHECK (NOT main OR mode = 'exclusive')
);
CREATE UNIQUE INDEX space_grants_exclusive ON space_grants (space_id) WHERE mode = 'exclusive';
CREATE UNIQUE INDEX space_grants_main ON space_grants (agent_id) WHERE main;
CREATE INDEX space_grants_agent ON space_grants (agent_id);

-- Whose a command is. The row comes before the command, so there is none that
-- belongs to nobody, and goes when the machine has forgotten the command.
CREATE TABLE space_processes (
    space_id   uuid        NOT NULL REFERENCES spaces (id) ON DELETE CASCADE,
    process_id text        NOT NULL,
    -- Without one, the agent is gone and the command has to end.
    agent_id   uuid        REFERENCES agents (person_id) ON DELETE SET NULL,
    started_at timestamptz NOT NULL,
    -- The Space was taken back from the agent, and the command may still run:
    -- it has to end, also when the agent has the Space again by then.
    ending     boolean     NOT NULL DEFAULT false,
    PRIMARY KEY (space_id, process_id)
);
CREATE INDEX space_processes_agent ON space_processes (agent_id);

-- +goose Down
DROP TABLE space_processes;
DROP TABLE space_grants;
DROP TABLE spaces;
