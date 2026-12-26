-- +goose Up

-- An account is called as its agent is, and name is what the platform was last known
-- to call it. When the two differ, the platform is still to be told, or did not want
-- it: name_problem is what it said then, which may be nothing. It is NULL while there
-- is no such problem.
ALTER TABLE im_accounts ADD COLUMN name_problem text;

-- +goose Down
ALTER TABLE im_accounts DROP COLUMN name_problem;
