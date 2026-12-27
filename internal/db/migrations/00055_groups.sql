-- +goose Up

-- A group on a messaging platform that agents are in with their accounts, and its
-- conversation, which is one for all of them: what is said there is written down once,
-- however many of their accounts it comes to. Its topic is what the group is called.
-- The user is a member of it as of a private chat.
CREATE TABLE group_chats (
    conversation_id uuid PRIMARY KEY REFERENCES conversations (id),
    platform        text NOT NULL,
    platform_name   text NOT NULL,
    -- The platform's own id for it, which may become another one.
    chat_id         text NOT NULL,
    -- The one it had before that, if it has become another: something that was said by
    -- then may come late, and is of this group.
    was_id          text NOT NULL DEFAULT '',
    -- Whether each account knows a message there by another id. Where they all have the
    -- same, one agent can reply to what only another one's account sent or was given.
    apart           boolean NOT NULL DEFAULT false,
    UNIQUE (platform, chat_id)
);

-- What the user decided for each agent that was ever brought into a group. While that is
-- nothing, the agent is told nothing of what is said there and may not speak.
CREATE TABLE group_agents (
    conversation_id uuid        NOT NULL REFERENCES group_chats (conversation_id),
    agent_id        uuid        NOT NULL REFERENCES agents (person_id),
    access          text        NOT NULL DEFAULT '' CHECK (access IN ('', 'allowed', 'muted', 'blocked')),
    -- Whether its account is in the group now. One that is there and blocked is to leave,
    -- which is tried until it is not there any more.
    present         boolean     NOT NULL,
    -- Who brought it in last, by the id they have for its account and as they are called
    -- there; empty when the platform did not tell.
    invited_by      text        NOT NULL DEFAULT '',
    inviter_name    text        NOT NULL DEFAULT '',
    joined_at       timestamptz NOT NULL,
    -- When it came, left or was seen there last, by the platform's clock: what is told of a
    -- time before that says nothing any more about whether it is there.
    stood_at        timestamptz NOT NULL,
    PRIMARY KEY (conversation_id, agent_id)
);
CREATE INDEX group_agents_agent ON group_agents (agent_id);

-- What a conversation is in which people from outside speak: private for a private chat,
-- group for a group, and empty for a main conversation or a room, where nobody but the
-- user and the agents can be. Whatever is only for one of these asks here, so that nobody
-- forgets a kind.
-- +goose StatementBegin
CREATE FUNCTION outside(conversation uuid) RETURNS text LANGUAGE sql STABLE AS $$
    SELECT CASE
        WHEN EXISTS (SELECT 1 FROM private_chats p WHERE p.conversation_id = conversation) THEN 'private'
        WHEN EXISTS (SELECT 1 FROM group_chats g WHERE g.conversation_id = conversation) THEN 'group'
        ELSE ''
    END
$$;
-- +goose StatementEnd

-- Whether an agent may find something that was said. In a group a whisper is between the
-- user and one agent: nobody else who is there may ever come upon it. Whatever finds a
-- message for an agent by anything but what was delivered to it asks here.
-- +goose StatementBegin
CREATE FUNCTION may_find(conversation uuid, author uuid, payload jsonb, agent uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT NOT payload ? 'whisper' OR outside(conversation) <> 'group' OR EXISTS (
        SELECT 1 FROM members m WHERE m.conversation_id = conversation AND m.person_id = agent
          AND (m.id = author OR COALESCE(payload->'to', '[]') ? m.id::text)
    )
$$;
-- +goose StatementEnd

-- What each account calls a message in a group. On some platforms it has another id for
-- every account that it comes to. said_at and the event tell then which are the same.
CREATE TABLE group_messages (
    account_id  uuid        NOT NULL REFERENCES im_accounts (id) ON DELETE CASCADE,
    platform_id text        NOT NULL,
    event_id    bigint      NOT NULL REFERENCES events (id) ON DELETE CASCADE,
    said_at     timestamptz NOT NULL,
    -- The group has another id since then, and the platform knows the message by this one no
    -- more: nothing can be a reply to it there.
    lapsed      boolean     NOT NULL DEFAULT false,
    PRIMARY KEY (account_id, platform_id)
);
CREATE INDEX group_messages_event ON group_messages (event_id);

-- How often somebody in a group can wake an agent within 24 hours, for each group by
-- itself, and each wake that counts.
ALTER TABLE agents ADD COLUMN group_limit integer NOT NULL DEFAULT 48 CHECK (group_limit BETWEEN 1 AND 500);
CREATE TABLE group_wakes (
    conversation_id uuid        NOT NULL,
    agent_id        uuid        NOT NULL,
    at              timestamptz NOT NULL,
    FOREIGN KEY (conversation_id, agent_id) REFERENCES group_agents (conversation_id, agent_id) ON DELETE CASCADE
);
CREATE INDEX group_wakes_at ON group_wakes (conversation_id, agent_id, at);

-- What an agent keeps about a group, as in person_memories. The user can change it too:
-- there is no step then.
CREATE TABLE group_memories (
    agent_id        uuid        NOT NULL,
    conversation_id uuid        NOT NULL REFERENCES group_chats (conversation_id),
    version         integer     NOT NULL CHECK (version > 0),
    text            text        NOT NULL,
    step            bigint,
    created_at      timestamptz NOT NULL,
    PRIMARY KEY (agent_id, conversation_id, version),
    FOREIGN KEY (agent_id, step) REFERENCES timeline (agent_id, seq) ON DELETE CASCADE
);

-- What somebody from outside is called in a group. In a private chat the topic says it.
ALTER TABLE members
    ADD COLUMN called text NOT NULL DEFAULT '',
    ADD COLUMN handle text NOT NULL DEFAULT '';

-- Whether an account is given all that is said in its groups, and not only what is said
-- to it: unknown until the platform was asked.
ALTER TABLE im_accounts ADD COLUMN hears_groups boolean;

-- Which of a group's topics something goes to; empty for the main one, and for a person.
ALTER TABLE im_outgoing ADD COLUMN topic text NOT NULL DEFAULT '';

-- invited: the user brought an agent into a group, for that agent in its main
-- conversation. group: something about a group the agent is in, for that agent alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced', 'program', 'forward', 'await', 'terminal', 'profile', 'avatar', 'invited', 'group'));

ALTER TABLE wake_rules DROP CONSTRAINT wake_rules_place_check;
ALTER TABLE wake_rules ADD CONSTRAINT wake_rules_place_check CHECK (place IN ('', 'main', 'rooms', 'private', 'groups'));
