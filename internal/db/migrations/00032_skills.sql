-- +goose Up

-- The ways of doing things that an agent wrote down for itself, each a directory
-- in its main Space. Every change of one is a version with all of its files, and
-- the last one holds: it is what another machine is given.
CREATE TABLE skills (
    agent_id    uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    name        text        NOT NULL,
    version     integer     NOT NULL CHECK (version > 0),
    description text        NOT NULL,
    -- That the agent deleted it is a version too. It has the description of the one
    -- before, and no files.
    deleted     boolean     NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL,
    PRIMARY KEY (agent_id, name, version)
);

-- A file that did not change is the same row of files in every version. That row
-- is part of no message, so no agent has it by its number.
CREATE TABLE skill_files (
    agent_id uuid    NOT NULL,
    name     text    NOT NULL,
    version  integer NOT NULL,
    -- Within the directory.
    path     text    NOT NULL,
    file_id  uuid    NOT NULL REFERENCES files (id),
    mode     integer NOT NULL,
    -- When it was changed as the machine has it, in nanoseconds: it is only ever
    -- compared with what the machine says the next time.
    modified bigint  NOT NULL,
    PRIMARY KEY (agent_id, name, version, path),
    FOREIGN KEY (agent_id, name, version) REFERENCES skills (agent_id, name, version) ON DELETE CASCADE
);
CREATE INDEX skill_files_file ON skill_files (file_id);

-- How the Skills of an agent and its machine stand.
CREATE TABLE skill_states (
    agent_id uuid        PRIMARY KEY REFERENCES agents (person_id) ON DELETE CASCADE,
    -- Which machine they are on, and what is still to be put back there.
    machine  jsonb       NOT NULL DEFAULT '{}',
    -- The directories that were not taken, since when and why.
    refused  jsonb       NOT NULL DEFAULT '[]',
    -- Why the last look there came to nothing; empty when it did not.
    problem  text        NOT NULL DEFAULT '',
    tried_at timestamptz NOT NULL,
    -- When one last went through.
    done_at  timestamptz
);

-- The list of Skills as it was when the context began, in words, and what of them
-- the agent was told since, so that it is told of each change once.
ALTER TABLE contexts ADD COLUMN skills text NOT NULL DEFAULT '', ADD COLUMN skills_known jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE contexts DROP COLUMN skills_known, DROP COLUMN skills;
DROP TABLE skill_states;
UPDATE files SET state = 'gone' WHERE id IN (SELECT file_id FROM skill_files);
DROP TABLE skill_files;
DROP TABLE skills;
