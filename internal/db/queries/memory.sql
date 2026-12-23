-- name: LatestMemory :one
SELECT * FROM memories WHERE agent_id = @agent_id AND name = @name ORDER BY version DESC LIMIT 1;

-- name: InsertMemory :exec
INSERT INTO memories (agent_id, name, version, text, step, created_at)
VALUES (@agent_id, @name, @version, @text, @step, @now);

-- name: CurrentMemories :many
-- The list and every document as they are now, those that are gone among them:
-- the list first, then the documents by name.
SELECT DISTINCT ON (name) * FROM memories WHERE agent_id = @agent_id ORDER BY name, version DESC;

-- name: MemoryVersions :many
-- The newest first.
SELECT * FROM memories WHERE agent_id = @agent_id AND name = @name ORDER BY version DESC;

-- name: SearchPast :many
-- What was said to an agent, what it said and its summaries, by any of the
-- patterns: those that match most of them first, then the newest. Without
-- patterns it is all in the time range, the oldest first. What the context
-- shows already comes last and is counted apart, so that it takes no place in
-- the limit. A context shows what was said by the call that said it, whose
-- result is the very next entry.
WITH past AS (
    SELECT t.seq, COALESCE(e.occurred_at, t.known_at) AS happened, COALESCE(e.payload, t.body)->>'text' AS words,
           EXISTS (SELECT 1 FROM context_items i
                   WHERE i.context_id = @context_id AND i.agent_id = t.agent_id
                     AND i.seq = t.seq + CASE WHEN t.kind = 'said' THEN 1 ELSE 0 END) AS shown
    FROM timeline t LEFT JOIN events e ON e.id = t.event_id
    WHERE t.agent_id = @agent_id AND (t.kind = 'summary' OR e.kind IN ('letter', 'message'))
), hits AS (
    SELECT p.seq, p.happened, p.shown AND cardinality(@patterns::text[]) > 0 AS shown,
           (SELECT count(*) FROM unnest(@patterns::text[]) AS w (pattern) WHERE p.words ILIKE w.pattern) AS found
    FROM past p
    WHERE p.words <> ''
      AND (sqlc.narg(since)::timestamptz IS NULL OR p.happened >= sqlc.narg(since))
      AND (sqlc.narg(until)::timestamptz IS NULL OR p.happened < sqlc.narg(until))
)
SELECT h.seq, h.shown::boolean AS shown,
       count(*) FILTER (WHERE NOT h.shown) OVER () AS total, count(*) FILTER (WHERE h.shown) OVER () AS total_shown
FROM hits h
WHERE h.found > 0 OR cardinality(@patterns::text[]) = 0
ORDER BY h.shown, h.found DESC,
         CASE WHEN h.found = 0 THEN h.happened END, CASE WHEN h.found = 0 THEN h.seq END,
         h.happened DESC, h.seq DESC
LIMIT @most;

-- name: PastAround :many
-- Some entries, and what was said right before and after each, up to reach on
-- either side, in order. place numbers all that was said.
WITH past AS (
    SELECT t.seq, t.kind, COALESCE(e.occurred_at, t.known_at) AS happened, COALESCE(e.payload, t.body)->>'text' AS words
    FROM timeline t LEFT JOIN events e ON e.id = t.event_id
    WHERE t.agent_id = @agent_id AND (t.kind = 'summary' OR e.kind IN ('letter', 'message'))
), placed AS (
    SELECT p.*, row_number() OVER (ORDER BY p.happened, p.seq) AS place FROM past p WHERE p.words <> ''
)
SELECT h.seq AS hit, n.seq, n.kind, n.place, n.happened::timestamptz AS happened, n.words::text AS words
FROM placed h JOIN placed n ON abs(n.place - h.place) <= @reach::bigint
WHERE h.seq = ANY(@seqs::bigint[])
ORDER BY n.place, h.seq;
