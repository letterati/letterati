-- +goose Up

-- What was sent along with a message. What is in the files lies in the object
-- storage, under the row's id. The row comes first, so that nothing lies there
-- that no row knows of.
CREATE TABLE files (
    id         uuid        PRIMARY KEY,
    -- What an agent calls it by: an id is long, and a model copies it wrong.
    number     bigint      NOT NULL GENERATED ALWAYS AS IDENTITY UNIQUE,
    name       text        NOT NULL,
    -- What its first bytes say that it is, whatever it is called.
    type       text        NOT NULL DEFAULT '',
    size       bigint      NOT NULL DEFAULT 0,
    sha256     bytea,
    -- Of a picture, as it is seen: one that a camera turned is measured upright.
    width      integer,
    height     integer,
    -- The type of the copy that is small enough for a model, which is made once
    -- so that a model is sent the same bytes each time. Empty when there is
    -- none: it is no picture, or none that can be opened.
    copy_type  text        NOT NULL DEFAULT '',
    copy_size  integer     NOT NULL DEFAULT 0,
    -- arriving: not all of it is there. ready: it is, and nothing needs it yet.
    -- kept: it is part of a message, or of what a tool showed an agent.
    -- gone: nothing will need it, and the storage is still to be cleared of it.
    state      text        NOT NULL DEFAULT 'arriving' CHECK (state IN ('arriving', 'ready', 'kept', 'gone')),
    -- The message it is part of. A picture that a tool showed is in none.
    event_id   bigint      REFERENCES events (id),
    created_at timestamptz NOT NULL,
    CHECK (event_id IS NULL OR state = 'kept')
);
CREATE INDEX files_unkept ON files (created_at) WHERE state <> 'kept';
CREATE INDEX files_event ON files (event_id) WHERE event_id IS NOT NULL;

-- +goose Down
-- What the messages say of their files stays in them: a core from before does
-- not read it. The files stay in the storage, where nothing knows of them.
DROP TABLE files;
