-- +goose Up

-- The links by which the user opens what an agent has in a Space: something that
-- listens at a port of the machine, or a file or directory. A link belongs to an
-- agent in a Space, and goes with the grant. Its name is a subdomain, and so there is
-- each only once in all of Letterati.
CREATE TABLE port_forwards (
    id         uuid        PRIMARY KEY,
    name       text        NOT NULL UNIQUE CHECK (name ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    space_id   uuid        NOT NULL,
    agent_id   uuid        NOT NULL,
    port       integer     CHECK (port BETWEEN 1 AND 65535),
    path       text        CHECK (path LIKE '/%'),
    -- Whether anybody can open it. Otherwise it is the user alone.
    public     boolean     NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    CHECK ((port IS NULL) <> (path IS NULL)),
    FOREIGN KEY (space_id, agent_id) REFERENCES space_grants (space_id, agent_id) ON DELETE CASCADE
);
CREATE INDEX port_forwards_grant ON port_forwards (space_id, agent_id);

-- That the user is signed in at a link. It is worth something there alone, and no
-- longer than the session it came of.
CREATE TABLE port_forward_logins (
    token_hash   bytea       PRIMARY KEY,
    forward_id   uuid        NOT NULL REFERENCES port_forwards (id) ON DELETE CASCADE,
    session_hash bytea       NOT NULL REFERENCES web_sessions (token_hash) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL
);
CREATE INDEX port_forward_logins_forward ON port_forward_logins (forward_id);
CREATE INDEX port_forward_logins_session ON port_forward_logins (session_hash);

-- forward: what the user did about an agent's links. It alone is told.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward'));
