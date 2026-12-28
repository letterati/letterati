-- +goose Up

-- How long after they last did something at a page the user still counts as being there.
ALTER TABLE installation ADD COLUMN away_minutes integer NOT NULL DEFAULT 15 CHECK (away_minutes IN (10, 15));

-- What the core needs for browser notifications and nobody enters, sealed by
-- internal/vault: the pair of keys it signs with, and the signed authorization for each
-- push service, which is used again for some hours, since they limit how often it may be
-- a new one.
CREATE TABLE push_secrets (
    name    text        PRIMARY KEY,
    sealed  bytea       NOT NULL,
    made_at timestamptz NOT NULL
);

-- The browsers that the user registered for notifications. They are the user's, and serve
-- all agents.
CREATE TABLE push_devices (
    id           uuid        PRIMARY KEY,
    -- The login it was registered in. Without one, or once that has expired, nothing is
    -- sent to it.
    session      bytea       REFERENCES web_sessions (token_hash) ON DELETE SET NULL,
    name         text        NOT NULL,
    -- What the browser and its system are, as the page saw them.
    platform     text        NOT NULL,
    -- The SHA-256 of the address the push service gave out, which nobody may read here:
    -- whoever knows that can have the device show something.
    fingerprint  bytea       NOT NULL UNIQUE,
    -- That address and the keys of the browser, sealed.
    subscription bytea       NOT NULL,
    expires_at   timestamptz,
    enabled      boolean     NOT NULL DEFAULT false,
    -- The push service said that there is no such subscription any more, or it can no
    -- longer be opened.
    gone         boolean     NOT NULL DEFAULT false,
    -- Another one with each change, so that nobody changes what they have not seen, and
    -- what became of an old subscription is not said of the new one.
    revision     bigint      NOT NULL DEFAULT 1,
    created_at   timestamptz NOT NULL,
    tested_at    timestamptz,
    -- What the push service answered last: internal/push.
    last_result  text        NOT NULL DEFAULT ''
);

-- Whether something can be sent to a device now, if the user wants that.
-- +goose StatementBegin
CREATE FUNCTION push_reaches(device uuid, at timestamptz) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (
        SELECT 1 FROM push_devices d JOIN web_sessions w ON w.token_hash = d.session
        WHERE d.id = device AND NOT d.gone AND w.expires_at > at AND (d.expires_at IS NULL OR d.expires_at > at)
    )
$$;
-- +goose StatementEnd

-- What an agent said that a device is to tell of, unless the user reads it first. It is
-- written in the transaction that writes the words.
CREATE TABLE pushes (
    device_id  uuid        NOT NULL REFERENCES push_devices (id) ON DELETE CASCADE,
    event_id   bigint      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    agent_id   uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    -- over: it was sent, or may have been, or will not be. It is never sent again.
    state      text        NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'sending', 'over')),
    attempts   integer     NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    due_at     timestamptz NOT NULL,
    -- After that it is not sent any more, and some time later the row goes.
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (device_id, event_id)
);
CREATE INDEX pushes_event ON pushes (event_id);
CREATE INDEX pushes_waiting ON pushes (due_at) WHERE state = 'waiting';
