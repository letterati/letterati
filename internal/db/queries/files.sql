-- name: InsertFile :one
INSERT INTO files (id, name, created_at) VALUES (@id, @name, @now) RETURNING *;

-- name: FinishFile :one
-- All of it is in the storage. No row comes back when it was given up meanwhile.
UPDATE files SET state = 'ready', type = @type, size = @size, sha256 = @sha256, width = @width, height = @height, copy_type = @copy_type, copy_size = @copy_size
WHERE id = @id AND state = 'arriving' RETURNING *;

-- name: GetFile :one
SELECT * FROM files WHERE id = @id;

-- name: LockFiles :many
-- Files for a message, held so that none is cleared away while it is recorded.
SELECT * FROM files WHERE id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- name: KeepFiles :execrows
UPDATE files SET state = 'kept', event_id = sqlc.narg(event_id) WHERE id = ANY(@ids::uuid[]) AND state = 'ready';

-- name: FileForAgent :one
-- By its number, when it was said in a conversation the agent is in now. A sticker that an
-- agent sent is in the library of that one, and in no message alone: it goes by those that
-- have it.
SELECT f.* FROM files f
WHERE f.number = @number AND f.state = 'kept' AND (
    EXISTS (
        SELECT 1 FROM events e JOIN members m ON m.conversation_id = e.conversation_id AND m.person_id = @agent_id::uuid AND m.left_at IS NULL
        WHERE e.id = f.event_id AND may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)
    ) OR EXISTS (
        SELECT 1 FROM events e JOIN members m ON m.conversation_id = e.conversation_id AND m.person_id = @agent_id::uuid AND m.left_at IS NULL
        WHERE (e.payload ? 'emoji' OR e.payload->'files'->0 ? 'sticker') AND e.payload->'files'->0->>'id' = f.id::text
          AND may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)
    ));

-- name: FileOfConversation :one
-- By its number, when it was said there and the agent may find it, stickers as above.
SELECT f.* FROM files f
WHERE f.number = @number AND f.state = 'kept' AND (
    EXISTS (
        SELECT 1 FROM events e
        WHERE e.id = f.event_id AND e.conversation_id = @conversation_id::uuid AND may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)
    ) OR EXISTS (
        SELECT 1 FROM events e
        WHERE e.conversation_id = @conversation_id::uuid AND (e.payload ? 'emoji' OR e.payload->'files'->0 ? 'sticker') AND e.payload->'files'->0->>'id' = f.id::text
          AND may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)
    ));

-- name: GiveUpFile :exec
UPDATE files SET state = 'gone' WHERE id = @id AND state IN ('arriving', 'ready');

-- name: GiveUpFiles :exec
-- What nobody sent, and what a core that was killed was still taking.
UPDATE files SET state = 'gone' WHERE state IN ('arriving', 'ready') AND created_at < @before;

-- name: GoneFiles :many
SELECT id FROM files WHERE state = 'gone' ORDER BY created_at LIMIT 100;

-- name: DeleteFile :exec
DELETE FROM files WHERE id = @id AND state = 'gone';

-- name: AreSameFiles :one
-- Whether what is in some files is what is in others, in their order.
SELECT (ARRAY(SELECT f.sha256 FROM unnest(@was::uuid[]) WITH ORDINALITY w (id, nth) JOIN files f ON f.id = w.id ORDER BY w.nth)
    = ARRAY(SELECT f.sha256 FROM unnest(@came::uuid[]) WITH ORDINALITY w (id, nth) JOIN files f ON f.id = w.id ORDER BY w.nth))::boolean;
