-- name: EnsureInstallation :one
-- Makes the row on the first start and returns the one there ever is. The
-- update changes nothing; without it a conflict would return no row.
INSERT INTO installation (created_at)
VALUES (@now)
ON CONFLICT (singleton) DO UPDATE SET singleton = true
RETURNING *;
