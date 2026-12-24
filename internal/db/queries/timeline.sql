-- name: OpenContext :one
SELECT * FROM contexts WHERE member_id = @member_id AND closed_at IS NULL;

-- name: CloseContext :exec
UPDATE contexts SET closed_at = @now::timestamptz WHERE member_id = @member_id AND closed_at IS NULL;

-- name: CreateContext :exec
INSERT INTO contexts (id, member_id, follows, system, room, memory, tools, created_at)
VALUES (@id, @member_id, @follows, @system, @room, @memory, @tools, @now);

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
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author
FROM events e LEFT JOIN members m ON m.id = e.author_id
WHERE e.id = ANY(@ids::bigint[]);

-- name: HasSaid :one
-- Whether a member has said exactly this, with files of the same names and
-- sizes, in its conversation since it last
-- heard something there. The same agent may be awake elsewhere, and what it
-- says and hears in that place counts there.
WITH here AS (
    SELECT t.seq, t.kind, t.event_id FROM timeline t JOIN contexts c ON c.id = t.context_id
    WHERE t.agent_id = @agent_id AND c.member_id = @member_id AND t.kind IN ('said', 'heard')
)
SELECT EXISTS (
    SELECT 1 FROM here h JOIN events e ON e.id = h.event_id
    WHERE h.kind = 'said' AND e.payload->>'text' = @text::text
      AND COALESCE((SELECT jsonb_agg(jsonb_build_array(f->'name', f->'size')) FROM jsonb_array_elements(e.payload->'files') f), '[]') = @files::jsonb
      AND h.seq > (SELECT COALESCE(max(o.seq), 0) FROM here o WHERE o.kind = 'heard')
);

-- name: LastZone :one
-- Where the user last was, as far as anybody knows; empty when nobody does.
SELECT COALESCE((
    SELECT e.tz FROM events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id
    WHERE p.kind = 'user' AND e.tz <> '' ORDER BY e.id DESC LIMIT 1
), '')::text;
