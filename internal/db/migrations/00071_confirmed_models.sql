-- +goose Up

-- The models of which the user said that they take enough for an agent, where the provider's
-- list says less or nothing. A row may outlive the choice of its model: what the user said
-- still holds when that is chosen again.
CREATE TABLE confirmed_models (
    provider text NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text NOT NULL,
    PRIMARY KEY (provider, model)
);

-- Until now they said it with a number, which could not be less than enough.
INSERT INTO confirmed_models (provider, model)
SELECT provider, model FROM provider_models WHERE custom_context_length >= 128000;

DROP TABLE provider_models;
