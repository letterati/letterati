-- +goose Up

-- What an agent collected: stickers, which are sent as messages of their own, and custom
-- emoji, which stand within words and can only be sent on the platform they are from. Only
-- the agent adds, changes and deletes them. What it deleted stays, so that one can see what
-- it had.
CREATE TABLE stickers (
    id          uuid        PRIMARY KEY,
    agent_id    uuid        NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    kind        text        NOT NULL CHECK (kind IN ('sticker', 'custom_emoji')),
    -- What the agent calls it by, and what it wrote down about when to use it.
    name        text        NOT NULL CHECK (name <> ''),
    note        text        NOT NULL DEFAULT '',
    favorite    boolean     NOT NULL DEFAULT false,
    -- The file, whose copy for models is a still picture of one that moves.
    file_id     uuid        NOT NULL REFERENCES files (id),
    -- Of the file, to know it again when it comes under another id.
    sha256      bytea       NOT NULL,
    format      text        NOT NULL CHECK (format IN ('static', 'animated', 'video')),
    -- The emoji that it stands for.
    emoji       text        NOT NULL DEFAULT '',
    -- What it is on the platform it is from, which are all empty for one out of a Space: the
    -- platform, its id for the file that is the same for every account, that of a custom
    -- emoji, and the set it belongs to.
    platform    text        NOT NULL DEFAULT '',
    unique_id   text        NOT NULL DEFAULT '',
    emoji_id    text        NOT NULL DEFAULT '',
    set_name    text        NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL,
    deleted_at  timestamptz,
    CHECK ((kind = 'custom_emoji') = (emoji_id <> ''))
);
CREATE UNIQUE INDEX stickers_name ON stickers (agent_id, name) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX stickers_unique_id ON stickers (agent_id, platform, unique_id) WHERE deleted_at IS NULL AND unique_id <> '' AND emoji_id = '';
CREATE UNIQUE INDEX stickers_emoji_id ON stickers (agent_id, platform, emoji_id) WHERE deleted_at IS NULL AND emoji_id <> '';
CREATE UNIQUE INDEX stickers_file ON stickers (agent_id, kind, sha256) WHERE deleted_at IS NULL;

-- Each change to one of them, with how it was after that.
CREATE TABLE sticker_changes (
    id         bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sticker_id uuid        NOT NULL REFERENCES stickers (id) ON DELETE CASCADE,
    change     text        NOT NULL CHECK (change IN ('added', 'renamed', 'noted', 'favored', 'unfavored', 'deleted')),
    name       text        NOT NULL,
    note       text        NOT NULL,
    favorite   boolean     NOT NULL,
    -- The step of the agent that did it; none when a program in a Space did.
    agent_id   uuid        NOT NULL,
    step       bigint,
    created_at timestamptz NOT NULL,
    FOREIGN KEY (agent_id, step) REFERENCES timeline (agent_id, seq) ON DELETE CASCADE
);
CREATE INDEX sticker_changes_of ON sticker_changes (sticker_id, id);

-- What an account calls a file that it has sent as a sticker or was given as one. It is sent
-- again by that, and uploaded only when the platform does not know it any more.
CREATE TABLE im_sticker_files (
    account_id  uuid NOT NULL REFERENCES im_accounts (id) ON DELETE CASCADE,
    sha256      bytea NOT NULL,
    platform_id text NOT NULL,
    PRIMARY KEY (account_id, sha256)
);

-- The pictures of the custom emoji that came up in what was said, which come with their ids
-- alone. Each is fetched once for all agents. A message has those in it as it has its files,
-- and no agent has one by its number.
CREATE TABLE custom_emoji (
    platform text  NOT NULL,
    emoji_id text  NOT NULL,
    file_id  uuid  NOT NULL REFERENCES files (id),
    -- As events.Sticker has it.
    is_of    jsonb NOT NULL,
    PRIMARY KEY (platform, emoji_id)
);

-- The messages with stickers or custom emoji: what an agent has sent is counted over them,
-- and an agent is given a sticker by its number that was said to it and is in the library
-- of another.
CREATE INDEX events_stickers ON events (conversation_id, author_id) WHERE payload ? 'emoji' OR payload->'files'->0 ? 'sticker';
