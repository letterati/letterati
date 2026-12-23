-- +goose Up

-- One row per installation, made on the first start.
CREATE TABLE installation (
    singleton  boolean     PRIMARY KEY DEFAULT true CHECK (singleton),
    install_id uuid        NOT NULL DEFAULT gen_random_uuid(),
    created_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE installation;
