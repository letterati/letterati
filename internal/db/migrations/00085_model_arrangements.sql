-- +goose Up

-- How the models that an agent talks with stand where somebody put them otherwise than its
-- list has them, whether that is its own or the default one: the agent itself, or the user for
-- it. It is kept beside the list, so that what the user adds there or takes out holds for the
-- agent all the same.
CREATE TABLE model_arrangements (
    agent_id uuid        PRIMARY KEY REFERENCES agents (person_id) ON DELETE CASCADE,
    -- Who did it last, and when.
    by_agent boolean     NOT NULL,
    at       timestamptz NOT NULL,
    -- The models it is about, each with an effort where that is another than in the list:
    -- [{"provider": "openai", "model": "gpt", "effort": "high"}]. Only with ordered does their
    -- order count. None is left once the user has gone back to the list.
    models   jsonb       NOT NULL,
    ordered  boolean     NOT NULL,
    -- How the models stood when the agent last heard of it in its main conversation. Once they
    -- stand otherwise it is told there.
    known    text        NOT NULL
);
