-- +goose Up

-- A provider that is connected: how to reach it, and nothing about what it
-- is used for.
CREATE TABLE providers (
    id           text        PRIMARY KEY,
    -- Sealed by internal/vault under 'provider:' and the id.
    credential   bytea       NOT NULL,
    -- Whose account it is, where the provider says.
    account      text        NOT NULL DEFAULT '',
    -- In place of the provider's own address; empty keeps it.
    base_url     text        NOT NULL DEFAULT '',
    connected_at timestamptz NOT NULL
);

-- Which model serves which use, such as 'chat'. Any use may take any
-- provider's model. One that is not here has none yet.
CREATE TABLE usages (
    usage    text PRIMARY KEY,
    provider text NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text NOT NULL
);

-- ChatGPT gives an installation a client of its own at the first login. It is
-- kept after disconnecting: a second one would stay in the owner's ChatGPT
-- account for good.
CREATE TABLE chatgpt_client (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    client_id text    NOT NULL
);

-- +goose Down
DROP TABLE chatgpt_client;
DROP TABLE usages;
DROP TABLE providers;
