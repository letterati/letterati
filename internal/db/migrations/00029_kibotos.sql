-- +goose Up

-- The account with Kibotos Cloud that the machines of the third kind of Space are
-- made with. One for the installation.
CREATE TABLE kibotos_account (
    singleton  boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    -- Another one with another organisation, and the same when only the key is new:
    -- to a key of another organisation a machine that is there looks like one that
    -- is gone.
    id         uuid        NOT NULL,
    -- An API key, sealed by internal/vault under 'kibotos'.
    api_key    bytea       NOT NULL,
    created_at timestamptz NOT NULL
);

-- What the machine is that comes with an agent's first letter.
ALTER TABLE installation ADD COLUMN first_machine text NOT NULL DEFAULT 'container' CHECK (first_machine IN ('container', 'kibotos'));

-- What config has for this kind is which machine it is, its size and zone, whether
-- it is to run all the time, and what is needed to make it only once.
ALTER TABLE spaces DROP CONSTRAINT spaces_kind_check;
ALTER TABLE spaces ADD CONSTRAINT spaces_kind_check CHECK (kind IN ('ssh', 'container', 'kibotos'));
-- When something was last done there, about to the minute. Only for this kind, whose
-- machines are stopped when they are not used.
ALTER TABLE spaces ADD COLUMN used_at timestamptz;

-- As leaving_containers: the machines of deleted Spaces that are still to be
-- deleted there, with their files.
CREATE TABLE leaving_workspaces (
    space_id     uuid        PRIMARY KEY,
    -- Empty when it was asked for, and nobody knows whether it was made.
    workspace_id text        NOT NULL,
    account_id   uuid        NOT NULL,
    since        timestamptz NOT NULL
);

-- +goose Down
DROP TABLE leaving_workspaces;
-- A core from before knows no such Space. The machines stay, and stop by themselves
-- within the hour.
UPDATE coding_agents c SET space_name = s.name FROM spaces s WHERE s.kind = 'kibotos' AND c.space_id = s.id;
DELETE FROM spaces WHERE kind = 'kibotos';
ALTER TABLE spaces DROP COLUMN used_at;
ALTER TABLE spaces DROP CONSTRAINT spaces_kind_check;
ALTER TABLE spaces ADD CONSTRAINT spaces_kind_check CHECK (kind IN ('ssh', 'container'));
ALTER TABLE installation DROP COLUMN first_machine;
DROP TABLE kibotos_account;
