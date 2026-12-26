-- +goose Up

-- What went wrong and the user has to know of, for the administration to show. It is kept
-- for good, and no agent is told of any. What an error said is not in here: it may hold
-- what somebody wrote, a file's name or a key.
CREATE TABLE notices (
    id                    uuid        PRIMARY KEY,
    -- unanswered: no model does what an agent asks. defect: a wake or a tool failed for a
    -- reason of the core's own. file: one the user sent from a messaging platform was not
    -- kept. machine: one of Kibotos Cloud was not stopped or deleted. passing: an agent
    -- passes on between two of its conversations again and again.
    kind                  text        NOT NULL CHECK (kind IN ('unanswered', 'defect', 'file', 'machine', 'passing')),
    -- The same for whatever counts as the same thing.
    subject               text        NOT NULL,
    -- Whether that is counted here when it happens again. Only the latest of a subject
    -- does, and for some hours.
    counting              boolean     NOT NULL DEFAULT true,
    count                 integer     NOT NULL DEFAULT 1,
    first_at              timestamptz NOT NULL,
    last_at               timestamptz NOT NULL,
    agent_id              uuid        REFERENCES agents (person_id) ON DELETE SET NULL,
    -- Not a reference: it is worth something when the Space is gone, too.
    space_id              uuid,
    -- The two of passing.
    conversation_id       uuid        REFERENCES conversations (id) ON DELETE SET NULL,
    other_conversation_id uuid        REFERENCES conversations (id) ON DELETE SET NULL,
    -- notices.Details, of the last time.
    details               jsonb       NOT NULL,
    -- Since when passing goes on without having stopped in between. It may have begun
    -- before this row.
    going_since           timestamptz,
    -- What was sent of it to the user on a messaging platform, and what that was called
    -- then; neither when it stands here alone.
    outgoing_id           bigint      REFERENCES im_outgoing (id) ON DELETE SET NULL,
    platform_name         text        NOT NULL DEFAULT '',
    -- Whether the user has opened the page since it was added.
    seen                  boolean     NOT NULL DEFAULT false
);
-- With this, two that write of the same thing at once write one row.
CREATE UNIQUE INDEX notices_counting ON notices (subject) WHERE counting;
CREATE INDEX notices_subject ON notices (subject, last_at);
CREATE INDEX notices_latest ON notices (last_at DESC, id);
CREATE INDEX notices_unseen ON notices (id) WHERE NOT seen;
