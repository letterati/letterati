-- +goose Up

-- What turns the user's recordings into words, once they chose that, or that
-- nothing does; empty is nothing. It is not among the usages: there a choice goes
-- away with its provider, and the recordings would go to another one, which nobody
-- has chosen.
CREATE TABLE hearing (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    provider  text    NOT NULL,
    model     text    NOT NULL,
    CHECK ((provider = '') = (model = ''))
);

-- +goose Down
DROP TABLE hearing;
