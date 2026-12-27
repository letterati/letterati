-- +goose Up

-- The voices an agent has to say something aloud, in the order in which they are taken: the
-- next one where one cannot be had. The user chooses them. Like the models of a list they
-- stay when their provider is disconnected, and are passed over until it is there again.
CREATE TABLE agent_voices (
    agent_id uuid    NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    place    integer NOT NULL,
    provider text    NOT NULL CHECK (provider <> ''),
    -- What the provider calls it by, and what it is called for people.
    voice    text    NOT NULL CHECK (voice <> ''),
    name     text    NOT NULL CHECK (name <> ''),
    PRIMARY KEY (agent_id, place),
    UNIQUE (agent_id, provider, voice)
);
