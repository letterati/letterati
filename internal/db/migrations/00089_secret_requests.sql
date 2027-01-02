-- +goose Up

-- What an agent or a coding agent asks the user for that no model may see, such as a key.
-- What the user enters is never here, nor anywhere else in the database: it goes from their
-- page to the machine, into files or to a command, and is forgotten.
CREATE TABLE secret_requests (
    id              uuid        PRIMARY KEY,
    -- What whoever asks calls it by, as in secret_7.
    number          bigint      NOT NULL GENERATED ALWAYS AS IDENTITY UNIQUE,
    conversation_id uuid        NOT NULL REFERENCES conversations (id) ON DELETE CASCADE,
    -- Who asks: an agent or a coding agent, where it does.
    member_id       uuid        NOT NULL REFERENCES members (id) ON DELETE CASCADE,
    -- No foreign key, and what the Space was called: that it is deleted has to be shown, too.
    space_id        uuid        NOT NULL,
    space_name      text        NOT NULL,
    -- internal/secrets.Asked: what each is called and where it goes.
    body            jsonb       NOT NULL,
    -- open: the user has not entered it. sending: it is on its way to the machine. running: the
    -- command has it and has not ended. The rest is for good.
    state           text        NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'sending', 'running', 'done', 'declined', 'withdrawn')),
    -- How often the user has entered it. A command has another id each time.
    tries           integer     NOT NULL DEFAULT 0,
    -- internal/secrets.Problem: why it came to nothing the last time.
    problem         jsonb,
    asked_at        timestamptz NOT NULL,
    settled_at      timestamptz
);
CREATE INDEX secret_requests_open ON secret_requests (conversation_id) WHERE state IN ('open', 'sending', 'running');

-- secret: that somebody asked for one, where it stands in a conversation for the user.
-- secret_settled: what became of it, for whoever asked.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'listener', 'terminal', 'profile', 'avatar', 'invited', 'group', 'reaction', 'away', 'edited', 'secret', 'secret_settled'));

-- What a coding agent asks for waits for the user as what it asks them to approve does.
ALTER TABLE user_waits ADD COLUMN secret_id uuid REFERENCES secret_requests (id) ON DELETE CASCADE;
