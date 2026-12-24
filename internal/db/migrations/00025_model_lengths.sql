-- +goose Up

-- How much a compatible provider's model takes, in tokens; 0 where it is not
-- known. A service has many models, which differ in it, and agents that share one
-- share its length. A row may outlive the choice of its model: what the user said
-- still holds when that is chosen again.
CREATE TABLE model_lengths (
    provider text    NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text    NOT NULL,
    -- By the provider's list, when the model was last chosen.
    listed   integer NOT NULL DEFAULT 0,
    -- By the user, which goes before the list.
    said     integer NOT NULL DEFAULT 0,
    PRIMARY KEY (provider, model)
);

-- Until now the user said it once for all models of a provider.
INSERT INTO model_lengths (provider, model, said)
SELECT u.provider, u.model, p.context_length
FROM (SELECT provider, model FROM usages UNION SELECT provider, model FROM agent_usages) AS u
JOIN providers p ON p.id = u.provider
WHERE p.context_length > 0;

ALTER TABLE providers DROP COLUMN context_length;

-- +goose Down
ALTER TABLE providers ADD COLUMN context_length integer NOT NULL DEFAULT 0;
-- The least of them is safe for all.
UPDATE providers p SET context_length = l.said
FROM (SELECT provider, min(said) AS said FROM model_lengths WHERE said > 0 GROUP BY provider) AS l
WHERE l.provider = p.id;
DROP TABLE model_lengths;
