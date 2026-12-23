-- +goose Up

-- When the owner first logged in. Until then every start prints a login code.
ALTER TABLE installation ADD COLUMN claimed_at timestamptz;

-- The one code that logs in, if any: a new one takes the old one's place,
-- and logging in uses it up. Only its hash is kept.
CREATE TABLE login_code (
    singleton  boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    code_hash  bytea       NOT NULL,
    -- Null for the code of a new installation: it waits for its owner.
    expires_at timestamptz
);

-- Only the token's hash is kept, so the table alone logs nobody in.
CREATE TABLE web_sessions (
    token_hash bytea       PRIMARY KEY,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE web_sessions;
DROP TABLE login_code;
ALTER TABLE installation DROP COLUMN claimed_at;
