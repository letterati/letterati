-- +goose Up

-- Everyone who takes part: the user, of whom a deployment has one, and the
-- agents. They are alike here on purpose: what one can do in a conversation,
-- the other can.
CREATE TABLE persons (
    id         uuid        PRIMARY KEY,
    kind       text        NOT NULL CHECK (kind IN ('user', 'agent')),
    -- The user's may be empty: nobody has to say it.
    name       text        NOT NULL,
    created_at timestamptz NOT NULL,
    CHECK (kind = 'user' OR name <> '')
);
CREATE UNIQUE INDEX persons_user ON persons (kind) WHERE kind = 'user';

-- A place to talk. It belongs to nobody.
CREATE TABLE conversations (
    id         uuid        PRIMARY KEY,
    created_at timestamptz NOT NULL
);

-- Who is in a conversation. Events are written by and delivered to members,
-- not persons: what is not a person may take part one day.
CREATE TABLE members (
    id              uuid        PRIMARY KEY,
    conversation_id uuid        NOT NULL REFERENCES conversations (id),
    person_id       uuid        NOT NULL REFERENCES persons (id),
    joined_at       timestamptz NOT NULL,
    left_at         timestamptz
);
CREATE UNIQUE INDEX members_present ON members (conversation_id, person_id) WHERE left_at IS NULL;
CREATE INDEX members_person ON members (person_id);

CREATE TABLE agents (
    person_id            uuid        PRIMARY KEY REFERENCES persons (id),
    -- The one it has with the user alone, for good.
    main_conversation_id uuid        NOT NULL UNIQUE REFERENCES conversations (id),
    -- Who it is, in words of the user's or its own.
    about                text        NOT NULL,
    -- What it calls the user; empty when they did not say.
    user_name            text        NOT NULL,
    -- The language its instructions are in.
    language             text        NOT NULL,
    -- The colour it chose, as an OKLCH hue; none until it does.
    hue                  smallint    CHECK (hue BETWEEN 0 AND 359),
    -- When a model first answered as this agent. Until then there is only a
    -- letter, which can still be rewritten.
    awake_at             timestamptz,
    -- Why it could not go on, while that lasts.
    problem              jsonb
);

-- What happened, once each. A message is an event.
CREATE TABLE events (
    -- The order in which things happened, as the core learned of them.
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- Makes it count once.
    request_id      text        NOT NULL UNIQUE,
    kind            text        NOT NULL CHECK (kind IN ('letter', 'message')),
    -- Some things happen in no conversation, or are nobody's doing.
    conversation_id uuid        REFERENCES conversations (id),
    author_id       uuid        REFERENCES members (id),
    payload         jsonb       NOT NULL,
    occurred_at     timestamptz NOT NULL,
    -- The zone it happened in, where that is known.
    tz              text        NOT NULL
);
CREATE INDEX events_conversation ON events (conversation_id, id);

-- An event on its way to a member. pending: it has not seen it. seen: it is
-- on its timeline, and what it does about it goes on. handled: that is over.
CREATE TABLE deliveries (
    event_id  bigint  NOT NULL REFERENCES events (id),
    member_id uuid    NOT NULL REFERENCES members (id),
    state     text    NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'seen', 'handled')),
    -- Whether it is a reason to wake up, or waits for one.
    wakes     boolean NOT NULL,
    PRIMARY KEY (event_id, member_id)
);
CREATE INDEX deliveries_open ON deliveries (member_id, event_id) WHERE state <> 'handled';

-- A member that has to wake up. The row stays until it has rested again, so
-- a core that was killed goes on where it was.
CREATE TABLE wakes (
    member_id uuid        PRIMARY KEY REFERENCES members (id),
    due_at    timestamptz NOT NULL,
    -- When the first reason came: more of them put the wake off, but not for
    -- ever.
    since     timestamptz NOT NULL
);

-- What a model was shown in one stretch of thinking. It only grows. When its
-- instructions change or it is too long, another follows, put together from
-- the timeline.
CREATE TABLE contexts (
    id         uuid        PRIMARY KEY,
    -- The agent, in the conversation it thinks about.
    member_id  uuid        NOT NULL REFERENCES members (id),
    follows    uuid        REFERENCES contexts (id),
    system     text        NOT NULL,
    -- json keeps the definitions as they were written, key by key, and with
    -- them the provider's cache.
    tools      json        NOT NULL,
    created_at timestamptz NOT NULL,
    closed_at  timestamptz
);
CREATE UNIQUE INDEX contexts_open ON contexts (member_id) WHERE closed_at IS NULL;

-- What an agent went through, across all its conversations. Append-only.
CREATE TABLE timeline (
    agent_id   uuid        NOT NULL REFERENCES agents (person_id),
    -- Without gaps within an agent.
    seq        bigint      NOT NULL CHECK (seq > 0),
    -- heard: an event reached it. said: it caused one. step: what one model
    -- call wrote, with its tool calls. result: what came back of a call.
    -- note: something the core tells it.
    kind       text        NOT NULL CHECK (kind IN ('heard', 'said', 'step', 'result', 'note')),
    -- When it came to know it, which may be long after it happened.
    known_at   timestamptz NOT NULL,
    context_id uuid        NOT NULL REFERENCES contexts (id),
    event_id   bigint      REFERENCES events (id),
    -- The agent's own part. internal/timeline has a type for each kind.
    body       jsonb       NOT NULL DEFAULT '{}',
    PRIMARY KEY (agent_id, seq),
    UNIQUE (agent_id, event_id),
    CHECK ((event_id IS NOT NULL) = (kind IN ('heard', 'said')))
);

-- What a context shows, in order.
CREATE TABLE context_items (
    context_id uuid    NOT NULL REFERENCES contexts (id),
    position   integer NOT NULL CHECK (position > 0),
    agent_id   uuid    NOT NULL,
    seq        bigint  NOT NULL,
    PRIMARY KEY (context_id, position),
    UNIQUE (context_id, seq),
    FOREIGN KEY (agent_id, seq) REFERENCES timeline (agent_id, seq)
);

-- +goose Down
DROP TABLE context_items;
DROP TABLE timeline;
DROP TABLE contexts;
DROP TABLE wakes;
DROP TABLE deliveries;
DROP TABLE events;
DROP TABLE agents;
DROP TABLE members;
DROP TABLE conversations;
DROP TABLE persons;
