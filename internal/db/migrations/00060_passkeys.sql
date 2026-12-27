-- +goose Up

-- The passkeys with which the user logs in to the Web UI. There is one user, so nothing
-- says whose they are.
CREATE TABLE passkeys (
    id            uuid        PRIMARY KEY,
    -- The host it was made for. A browser offers it nowhere else, so once server.public_url
    -- names another host it waits until that one comes back.
    host          text        NOT NULL,
    credential_id bytea       NOT NULL,
    -- What go-webauthn keeps of it: the public key, the flags and the counter.
    credential    jsonb       NOT NULL,
    name          text        NOT NULL,
    created_at    timestamptz NOT NULL,
    last_used_at  timestamptz,
    UNIQUE (host, credential_id)
);

-- When it was proved last in a session that this is the user: at login, or once more before
-- the passkeys are changed.
ALTER TABLE web_sessions ADD COLUMN proved_at timestamptz;
UPDATE web_sessions SET proved_at = created_at;
ALTER TABLE web_sessions ALTER COLUMN proved_at SET NOT NULL;

-- passkey: one was added or deleted.
ALTER TABLE notices DROP CONSTRAINT notices_kind_check;
ALTER TABLE notices ADD CONSTRAINT notices_kind_check CHECK (kind IN ('unanswered', 'defect', 'file', 'machine', 'passing', 'passkey'));
