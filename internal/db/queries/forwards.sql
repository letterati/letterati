-- name: InsertPortForward :execrows
-- Nothing when the name is taken.
INSERT INTO port_forwards (id, name, space_id, agent_id, port, path, created_at)
VALUES (@id, @name, @space_id, @agent_id, @port, @path, @now)
ON CONFLICT (name) DO NOTHING;

-- name: CountPortForwards :one
SELECT count(*) FROM port_forwards WHERE agent_id = @agent_id;

-- name: GetPortForward :one
SELECT * FROM port_forwards WHERE id = @id;

-- name: GetPortForwardNamed :one
SELECT * FROM port_forwards WHERE name = @name;

-- name: ListPortForwards :many
-- Those of an agent, the oldest first.
SELECT sqlc.embed(f), s.name AS space FROM port_forwards f JOIN spaces s ON s.id = f.space_id
WHERE f.agent_id = @agent_id ORDER BY f.created_at, f.name;

-- name: DeletePortForward :one
DELETE FROM port_forwards WHERE id = @id RETURNING *;

-- name: DeletePortForwardOf :one
DELETE FROM port_forwards WHERE name = @name AND agent_id = @agent_id RETURNING *;

-- name: SetPortForwardPublic :one
-- Nothing when it is so already.
UPDATE port_forwards SET public = @public WHERE id = @id AND public <> @public RETURNING *;

-- name: EndPortForwards :many
-- Those in a Space, or of an agent, or of one agent in one Space, the oldest first.
WITH gone AS (
    DELETE FROM port_forwards
    WHERE (sqlc.narg(space_id)::uuid IS NULL OR space_id = sqlc.narg(space_id)) AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id))
      AND (sqlc.narg(space_id)::uuid IS NOT NULL OR sqlc.narg(agent_id)::uuid IS NOT NULL)
    RETURNING id, name, agent_id, created_at
)
SELECT id, name, agent_id FROM gone ORDER BY created_at, name;

-- name: InsertPortForwardLogin :execrows
-- Nothing when the session has ended.
INSERT INTO port_forward_logins (token_hash, forward_id, session_hash, created_at)
SELECT @token_hash, @forward_id, s.token_hash, @now::timestamptz FROM web_sessions s
WHERE s.token_hash = @session_hash AND s.expires_at > @now::timestamptz;

-- name: IsPortForwardLogin :one
SELECT EXISTS (
    SELECT FROM port_forward_logins l JOIN web_sessions s ON s.token_hash = l.session_hash
    WHERE l.token_hash = @token_hash AND l.forward_id = @forward_id AND s.expires_at > @now::timestamptz
);
