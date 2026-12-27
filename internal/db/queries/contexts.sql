-- name: ContextsOfAgent :many
-- All contexts an agent ever had, the first one first, without what they are made of.
SELECT c.id, c.follows, c.created_at, c.closed_at, m.conversation_id
FROM contexts c JOIN members m ON m.id = c.member_id
WHERE m.person_id = @agent_id::uuid
ORDER BY c.created_at, c.id;

-- name: ContextOfAgent :one
SELECT sqlc.embed(c), m.conversation_id, outside(m.conversation_id)::text AS outside
FROM contexts c JOIN members m ON m.id = c.member_id
WHERE c.id = @id AND m.person_id = @agent_id::uuid;

-- name: ContextSummaries :many
-- The summaries with which contexts came to an end, and whether that was the end of a nap.
SELECT context_id, (body ? 'nap')::boolean AS nap FROM timeline
WHERE context_id = ANY(@ids::uuid[]) AND kind = 'summary';

-- name: ContextCalls :many
-- The calls of a model in some contexts, without what came of them, the first one first.
-- shown is how many entries of the context were in the request: those that stand before a
-- step, which takes the next place itself, and all of them for a summary, which has none
-- there. The last step of a nap is written down again as its summary, and was one call.
SELECT t.seq, t.kind, t.known_at, t.context_id, (t.body - '{text,reasoning,calls}'::text[])::jsonb AS body,
    COALESCE(
        (SELECT i.position - 1 FROM context_items i WHERE i.context_id = t.context_id AND i.seq = t.seq),
        (SELECT count(*) FROM context_items i WHERE i.context_id = t.context_id AND i.seq < t.seq)
    )::integer AS shown
FROM timeline t
WHERE t.context_id = ANY(@ids::uuid[]) AND t.kind IN ('step', 'summary') AND NOT (t.kind = 'summary' AND t.body ? 'nap')
ORDER BY t.seq;

-- name: CallsWithBefore :many
-- The same of some calls and of the one before each in its context.
WITH these AS (
    SELECT context_id, seq FROM timeline WHERE agent_id = @agent_id AND seq = ANY(@seqs::bigint[]) AND kind IN ('step', 'summary')
)
SELECT t.seq, t.kind, t.known_at, t.context_id, (t.body - '{text,reasoning,calls}'::text[])::jsonb AS body,
    COALESCE(
        (SELECT i.position - 1 FROM context_items i WHERE i.context_id = t.context_id AND i.seq = t.seq),
        (SELECT count(*) FROM context_items i WHERE i.context_id = t.context_id AND i.seq < t.seq)
    )::integer AS shown
FROM timeline t
WHERE t.agent_id = @agent_id AND NOT (t.kind = 'summary' AND t.body ? 'nap') AND t.seq IN (
    SELECT seq FROM these
    UNION ALL
    SELECT (SELECT max(o.seq) FROM timeline o WHERE o.context_id = x.context_id AND o.seq < x.seq AND o.kind IN ('step', 'summary')) FROM these x
)
ORDER BY t.seq;
