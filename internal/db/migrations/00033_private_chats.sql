-- +goose Up

-- external: somebody who writes to an agent on a messaging platform and is not the
-- user. They are neither the user nor an agent, and take part in nothing but their
-- private chats. What they are called is only known where they were met, so it is
-- the topic of each of these, and not here.
ALTER TABLE persons DROP CONSTRAINT persons_kind_check;
ALTER TABLE persons ADD CONSTRAINT persons_kind_check CHECK (kind IN ('user', 'agent', 'external'));
ALTER TABLE persons DROP CONSTRAINT persons_check;
ALTER TABLE persons ADD CONSTRAINT persons_check CHECK (kind <> 'agent' OR name <> '');

-- Which account on a platform is which person from outside, whichever agent they write
-- to. account is what the platform's adapter knows it by. One person may have several.
CREATE TABLE person_accounts (
    person_id uuid NOT NULL REFERENCES persons (id),
    platform  text NOT NULL,
    account   text NOT NULL,
    PRIMARY KEY (platform, account)
);
CREATE INDEX person_accounts_person ON person_accounts (person_id);

-- What the user decided for each agent on people from outside: whether those may talk with it
-- on whom nothing is decided, and how often somebody can wake it within 24 hours.
ALTER TABLE agents
    ADD COLUMN private_open  boolean NOT NULL DEFAULT false,
    ADD COLUMN private_limit integer NOT NULL DEFAULT 48 CHECK (private_limit BETWEEN 1 AND 500);

-- The conversation of an agent and somebody from outside, which is always the same one. The user
-- is a member of it as well, to read it and to speak with the agent there: the
-- external person does not see that. It is stopped while the external person is blocked.
CREATE TABLE private_chats (
    conversation_id uuid        PRIMARY KEY REFERENCES conversations (id),
    agent_id        uuid        NOT NULL REFERENCES agents (person_id),
    person_id       uuid        NOT NULL REFERENCES persons (id),
    -- Empty while nothing is decided on them: then private_open does.
    access          text        NOT NULL DEFAULT '' CHECK (access IN ('', 'allowed', 'blocked')),
    -- The platform, what it was called where they wrote, and their id there for the
    -- account they last wrote to.
    platform        text        NOT NULL,
    platform_name   text        NOT NULL,
    peer_id         text        NOT NULL,
    handle          text        NOT NULL,
    last_heard_at   timestamptz NOT NULL,
    UNIQUE (agent_id, person_id)
);

-- Each wake of an agent for what somebody from outside said. The limit counts them.
CREATE TABLE private_wakes (
    conversation_id uuid        NOT NULL REFERENCES private_chats ON DELETE CASCADE,
    at              timestamptz NOT NULL
);
CREATE INDEX private_wakes_at ON private_wakes (conversation_id, at);

-- What an agent keeps about somebody from outside, as in memories. It is not among those, so
-- that nothing which reads them can show it in the wrong place.
CREATE TABLE private_notes (
    agent_id   uuid        NOT NULL,
    person_id  uuid        NOT NULL REFERENCES persons (id),
    version    integer     NOT NULL CHECK (version > 0),
    text       text        NOT NULL,
    step       bigint      NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (agent_id, person_id, version),
    FOREIGN KEY (agent_id, step) REFERENCES timeline (agent_id, seq) ON DELETE CASCADE
);

-- access: the user decided who may talk with an agent, for that agent alone.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access'));

-- +goose Down

-- The private chats go, with all that happened there: to a core from before,
-- somebody from outside would be nobody it knows.
CREATE TEMPORARY TABLE entries_gone ON COMMIT DROP AS
    SELECT t.agent_id, t.seq FROM timeline t
    LEFT JOIN events e ON e.id = t.event_id
    JOIN contexts x ON x.id = t.context_id
    JOIN members m ON m.id = x.member_id
    WHERE m.conversation_id IN (SELECT conversation_id FROM private_chats) OR e.conversation_id IN (SELECT conversation_id FROM private_chats) OR e.kind = 'access';
DROP TABLE private_notes;
DROP TABLE private_wakes;
DELETE FROM context_items i USING entries_gone g WHERE g.agent_id = i.agent_id AND g.seq = i.seq;
DELETE FROM timeline t USING entries_gone g WHERE g.agent_id = t.agent_id AND g.seq = t.seq;
DELETE FROM contexts x USING members m WHERE m.id = x.member_id AND m.conversation_id IN (SELECT conversation_id FROM private_chats);
DELETE FROM deliveries d USING events e WHERE e.id = d.event_id AND (e.conversation_id IN (SELECT conversation_id FROM private_chats) OR e.kind = 'access');
DELETE FROM wakes w USING members m WHERE m.id = w.member_id AND m.conversation_id IN (SELECT conversation_id FROM private_chats);
DELETE FROM reminders r USING members m WHERE m.id = r.member_id AND m.conversation_id IN (SELECT conversation_id FROM private_chats);
UPDATE files f SET state = 'gone', event_id = NULL FROM events e WHERE e.id = f.event_id AND e.conversation_id IN (SELECT conversation_id FROM private_chats);
-- What the user has read stays read, as in 00015.
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'access')
FROM events e WHERE e.id = m.read_event_id AND e.kind = 'access';
DELETE FROM events WHERE conversation_id IN (SELECT conversation_id FROM private_chats) OR kind = 'access';
DELETE FROM members WHERE conversation_id IN (SELECT conversation_id FROM private_chats);
CREATE TEMPORARY TABLE chats_gone ON COMMIT DROP AS SELECT conversation_id FROM private_chats;
DROP TABLE private_chats;
DELETE FROM conversations WHERE id IN (SELECT conversation_id FROM chats_gone);
DROP TABLE person_accounts;
DELETE FROM persons WHERE kind = 'external';
-- Nobody could choose it any more, nor take it back.
DELETE FROM usages WHERE usage = 'outside';
DELETE FROM agent_usages WHERE usage = 'outside';

ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met'));
ALTER TABLE agents DROP COLUMN private_open, DROP COLUMN private_limit;
ALTER TABLE persons DROP CONSTRAINT persons_check;
ALTER TABLE persons ADD CONSTRAINT persons_check CHECK (kind = 'user' OR name <> '');
ALTER TABLE persons DROP CONSTRAINT persons_kind_check;
ALTER TABLE persons ADD CONSTRAINT persons_kind_check CHECK (kind IN ('user', 'agent'));
