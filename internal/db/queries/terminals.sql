-- name: InsertRoomTerminal :execrows
-- Nothing in a room that is archived.
INSERT INTO terminals (id, space_id, conversation_id, opened_at)
SELECT @id, @space_id, c.id, @now FROM conversations c WHERE c.id = @conversation_id AND c.archived_at IS NULL;

-- name: InsertOwnTerminal :execrows
-- A Space has one of its own, and one to sign in with each program.
INSERT INTO terminals (id, space_id, signs_in, opened_at) VALUES (@id, @space_id, sqlc.narg(signs_in), @now)
ON CONFLICT (space_id, COALESCE(signs_in, '')) WHERE conversation_id IS NULL DO NOTHING;

-- name: ListTerminalsOf :many
-- Those of a room in a Space, or without one the Space's own, or that to sign in with a
-- program.
SELECT * FROM terminals WHERE space_id = @space_id AND conversation_id IS NOT DISTINCT FROM sqlc.narg(conversation_id)::uuid
  AND signs_in IS NOT DISTINCT FROM sqlc.narg(signs_in)::text ORDER BY opened_at, id;

-- name: GetTerminalOf :one
SELECT * FROM terminals WHERE id = @id AND space_id = @space_id AND conversation_id IS NOT DISTINCT FROM sqlc.narg(conversation_id)::uuid
  AND signs_in IS NOT DISTINCT FROM sqlc.narg(signs_in)::text;

-- name: ListSignIns :many
SELECT signs_in::text AS program, opened_at FROM terminals WHERE space_id = @space_id AND signs_in IS NOT NULL ORDER BY opened_at, id;

-- name: ListTerminalsIn :many
SELECT * FROM terminals WHERE space_id = @space_id ORDER BY opened_at, id;

-- name: CountOpenTerminals :many
-- As far as is known: whoever ends one by itself leaves the row to be closed.
SELECT space_id, count(*)::integer AS open FROM terminals WHERE machine_stopped_at IS NULL GROUP BY space_id;

-- name: BeginTerminal :execrows
-- It is opened again.
UPDATE terminals SET machine_stopped_at = NULL WHERE id = @id;

-- name: DeleteTerminals :exec
DELETE FROM terminals WHERE id = ANY(@ids::uuid[]);

-- name: MarkTerminalsStopped :execrows
UPDATE terminals SET machine_stopped_at = @now::timestamptz WHERE space_id = @space_id AND machine_stopped_at IS NULL;

-- name: ListEndingTerminals :many
-- Those of rooms that were archived since, or that work elsewhere, or for which nothing
-- may be done there any more.
SELECT t.id FROM terminals t JOIN conversations c ON c.id = t.conversation_id
WHERE t.space_id = @space_id
  AND (c.archived_at IS NOT NULL OR c.space_id IS DISTINCT FROM t.space_id OR place_shut(c.id) <> '');
