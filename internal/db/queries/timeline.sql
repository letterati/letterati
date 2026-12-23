-- name: OpenContext :one
SELECT * FROM contexts WHERE member_id = @member_id AND closed_at IS NULL;

-- name: CloseContext :exec
UPDATE contexts SET closed_at = @now::timestamptz WHERE member_id = @member_id AND closed_at IS NULL;

-- name: CreateContext :exec
INSERT INTO contexts (id, member_id, follows, system, memory, tools, created_at)
VALUES (@id, @member_id, @follows, @system, @memory, @tools, @now);

-- name: AppendTimeline :one
INSERT INTO timeline (agent_id, seq, kind, known_at, context_id, event_id, body)
SELECT @agent_id, COALESCE(max(seq), 0) + 1, @kind, @known_at, @context_id, sqlc.narg(event_id), @body
FROM timeline WHERE agent_id = @agent_id
RETURNING seq;

-- name: ShowInContext :exec
INSERT INTO context_items (context_id, position, agent_id, seq)
SELECT @context_id, COALESCE((SELECT max(position) FROM context_items WHERE context_id = @context_id), 0) + x.n, @agent_id, x.seq
FROM unnest(@seqs::bigint[]) WITH ORDINALITY AS x (seq, n);

-- name: ContextEntries :many
SELECT sqlc.embed(t) FROM context_items i
JOIN timeline t ON t.agent_id = i.agent_id AND t.seq = i.seq
WHERE i.context_id = @context_id
ORDER BY i.position;

-- name: EventsByID :many
SELECT sqlc.embed(e), m.person_id AS author
FROM events e LEFT JOIN members m ON m.id = e.author_id
WHERE e.id = ANY(@ids::bigint[]);

-- name: HasSaid :one
-- Whether an agent has said exactly this since it last heard something.
SELECT EXISTS (
    SELECT 1 FROM timeline t JOIN events e ON e.id = t.event_id
    WHERE t.agent_id = @agent_id AND t.kind = 'said' AND e.payload->>'text' = @text::text
      AND t.seq > (SELECT COALESCE(max(h.seq), 0) FROM timeline h WHERE h.agent_id = @agent_id AND h.kind = 'heard')
);
