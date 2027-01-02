-- +goose Up

-- What the public list of models said when it was last read (internal/catalog), so that it is
-- there after a restart and while the list cannot be reached. There is one row at most.
CREATE TABLE model_catalog (
    singleton boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    read_at   timestamptz NOT NULL,
    -- The efforts that each model takes, by its name without the maker's:
    -- {"gpt-6-luna": ["none", "low", "medium", "high"], "gpt-4o": []}.
    efforts   jsonb       NOT NULL
);
