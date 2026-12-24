-- +goose Up

-- The accounts, such as bots, by which agents reach the user on messaging
-- platforms. A platform is only a name here: what is particular to it is in
-- its adapter (internal/im).
CREATE TABLE im_accounts (
    id             uuid        PRIMARY KEY,
    agent_id       uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    platform       text        NOT NULL,
    -- The platform's own id for it, what it is called there, and the name that
    -- finds it, if it has one.
    account        text        NOT NULL,
    name           text        NOT NULL,
    handle         text        NOT NULL,
    -- Sealed by internal/vault.
    credential     bytea       NOT NULL,
    -- How far the adapter has received. It is written together with what came
    -- until then, and only the adapter can read it.
    cursor         text        NOT NULL DEFAULT '',
    -- Why nothing gets through now; empty when it does. detail is what the
    -- platform said.
    problem        text        NOT NULL DEFAULT '',
    problem_detail text        NOT NULL DEFAULT '',
    -- The user there; none until they have shown who they are.
    peer_id        text,
    peer_name      text        NOT NULL DEFAULT '',
    peer_handle    text        NOT NULL DEFAULT '',
    paired_at      timestamptz,
    -- When the user last said something there.
    spoke_at       timestamptz,
    connected_at   timestamptz NOT NULL,
    UNIQUE (agent_id, platform),
    -- Two agents would take each other's messages away.
    UNIQUE (platform, account),
    CHECK ((peer_id IS NULL) = (paired_at IS NULL))
);

-- Links by which the user shows who they are on a platform: each works once,
-- and only the newest does. The old ones stay, so that whoever opens one can be
-- told, and nobody else is answered.
CREATE TABLE im_links (
    secret_hash bytea       PRIMARY KEY,
    account_id  uuid        NOT NULL REFERENCES im_accounts ON DELETE CASCADE,
    expires_at  timestamptz NOT NULL,
    used_at     timestamptz
);
CREATE INDEX im_links_account ON im_links (account_id);

-- What is sent to a platform, in the order of the ids for each account. It
-- stays, so that it is known what became of it after the account is gone.
CREATE TABLE im_outgoing (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    account_id  uuid        REFERENCES im_accounts ON DELETE SET NULL,
    -- What an agent said, of which this is all or a part; none when these are
    -- the core's own words.
    event_id    bigint      REFERENCES events ON DELETE CASCADE,
    -- Makes it count once, here and where a platform knows such a key.
    key         text        NOT NULL UNIQUE,
    -- Whom it is to; none for whoever is paired when it is sent.
    peer_id     text,
    text        text        NOT NULL,
    -- sending is written before the platform is asked: a core that finds it when
    -- it starts does not know whether it arrived. failed has a reason.
    state       text        NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting', 'sending', 'sent', 'failed')),
    reason      text        NOT NULL DEFAULT '',
    detail      text        NOT NULL DEFAULT '',
    tries       integer     NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL,
    due_at      timestamptz NOT NULL,
    -- When the platform was first asked and may have taken it.
    asked_at    timestamptz,
    -- The platform's id for the message.
    platform_id text        NOT NULL DEFAULT '',
    CHECK ((state = 'failed') = (reason <> ''))
);
CREATE INDEX im_outgoing_open ON im_outgoing (account_id, id) WHERE state IN ('waiting', 'sending');
CREATE INDEX im_outgoing_event ON im_outgoing (event_id);

-- im: something about an agent's accounts changed, or its words did not arrive.
-- It is for that agent alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im'));

-- +goose Down
DROP TABLE im_outgoing;
DROP TABLE im_links;
DROP TABLE im_accounts;
DELETE FROM context_items i USING timeline t, events e
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND e.id = t.event_id AND e.kind = 'im';
DELETE FROM timeline t USING events e WHERE e.id = t.event_id AND e.kind = 'im';
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND e.kind = 'im';
-- No page is told of these, so nobody has read up to one, and no coding agent
-- is in a main conversation.
DELETE FROM events WHERE kind = 'im';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily'));
