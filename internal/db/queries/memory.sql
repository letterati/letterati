-- name: LatestMemory :one
SELECT * FROM memories WHERE agent_id = @agent_id AND name = @name ORDER BY version DESC LIMIT 1;

-- name: MemoryAt :one
SELECT text FROM memories WHERE agent_id = @agent_id AND name = @name AND version = @version;

-- name: InsertMemory :exec
INSERT INTO memories (agent_id, name, version, text, step, created_at)
VALUES (@agent_id, @name, @version, @text, @step, @now);

-- name: CurrentMemories :many
-- What the agent keeps for itself and every note as they are now, those that are gone
-- among them: the former first, whose name is empty, then the notes by name.
SELECT DISTINCT ON (name) * FROM memories WHERE agent_id = @agent_id ORDER BY name, version DESC;

-- name: MemoryVersions :many
-- The newest first.
SELECT * FROM memories WHERE agent_id = @agent_id AND name = @name ORDER BY version DESC;

-- name: LatestPublicMemory :one
SELECT * FROM public_memories WHERE agent_id = @agent_id ORDER BY version DESC LIMIT 1;

-- name: PublicMemoryAt :one
SELECT text FROM public_memories WHERE agent_id = @agent_id AND version = @version;

-- name: InsertPublicMemory :exec
INSERT INTO public_memories (agent_id, version, text, step, created_at) VALUES (@agent_id, @version, @text, sqlc.narg(step), @now);

-- name: PublicMemoryVersions :many
-- The newest first.
SELECT * FROM public_memories WHERE agent_id = @agent_id ORDER BY version DESC;

-- name: SearchPast :many
-- What was said to an agent wherever it was, what it said and its summaries,
-- with the names of the files that came along, by any of the patterns: those that match most of them first, then the
-- newest. A sticker is found by what it is called and by the emoji it stands for, and so is
-- a custom emoji. What stands between the tags that a text may have is searched, and not
-- these. Without patterns it is all in the time range, the oldest first. What
-- the context shows already comes last and is counted apart, so that it takes
-- no place in the limit. A context shows what was said by the call that said
-- it, whose result is the very next entry. What reached the agent and it has
-- not looked at yet is no entry of its timeline: it goes by its event,
-- counted below zero. With member_id it is what that one heard and said.
WITH past AS (
    SELECT t.seq, COALESCE(e.occurred_at, t.known_at) AS happened,
           regexp_replace(COALESCE(e.payload, t.body)->>'text', '</?emoji[^<>]*>|<(mention|file) id="[^<>"]*">|</(mention|file)>', '', 'g') || COALESCE((SELECT string_agg(' ' || concat_ws(' ', f->>'name', f->>'emoji', f->'sticker'->>'name', f->'sticker'->>'emoji'), '') FROM jsonb_array_elements(COALESCE(e.payload->'files', '[]') || COALESCE(e.payload->'named', '[]')) f), '') AS words,
           EXISTS (SELECT 1 FROM context_items i
                   WHERE i.context_id = @context_id AND i.agent_id = t.agent_id
                     AND i.seq = t.seq + CASE WHEN t.kind = 'said' THEN 1 ELSE 0 END) AS shown
    FROM timeline t LEFT JOIN events e ON e.id = t.event_id
    WHERE t.agent_id = @agent_id AND (t.kind = 'summary' OR e.kind IN ('letter', 'message', 'edited', 'pass'))
      AND (sqlc.narg(member_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM contexts x WHERE x.id = t.context_id AND x.member_id = sqlc.narg(member_id)))
    UNION ALL
    SELECT -e.id, e.occurred_at,
           regexp_replace(e.payload->>'text', '</?emoji[^<>]*>|<(mention|file) id="[^<>"]*">|</(mention|file)>', '', 'g') || COALESCE((SELECT string_agg(' ' || concat_ws(' ', f->>'name', f->>'emoji', f->'sticker'->>'name', f->'sticker'->>'emoji'), '') FROM jsonb_array_elements(COALESCE(e.payload->'files', '[]') || COALESCE(e.payload->'named', '[]')) f), ''), false
    FROM members m JOIN deliveries d ON d.member_id = m.id JOIN events e ON e.id = d.event_id
    WHERE m.person_id = @agent_id::uuid AND d.state IN ('pending', 'unheard') AND e.kind IN ('letter', 'message', 'edited', 'pass')
      AND (sqlc.narg(member_id)::uuid IS NULL OR m.id = sqlc.narg(member_id))
), hits AS (
    SELECT p.seq, p.happened, p.shown AND cardinality(@patterns::text[]) > 0 AS shown,
           (SELECT count(*) FROM unnest(@patterns::text[]) AS w (pattern) WHERE p.words ILIKE w.pattern) AS found
    FROM past p
    WHERE p.words <> ''
      AND (sqlc.narg(since)::timestamptz IS NULL OR p.happened >= sqlc.narg(since))
      AND (sqlc.narg(until)::timestamptz IS NULL OR p.happened < sqlc.narg(until))
)
SELECT h.seq::bigint AS seq, h.shown::boolean AS shown,
       count(*) FILTER (WHERE NOT h.shown) OVER () AS total, count(*) FILTER (WHERE h.shown) OVER () AS total_shown
FROM hits h
WHERE h.found > 0 OR cardinality(@patterns::text[]) = 0
ORDER BY h.shown, h.found DESC,
         CASE WHEN h.found = 0 THEN h.happened END, CASE WHEN h.found = 0 THEN h.seq END,
         h.happened DESC, h.seq DESC
LIMIT @most;

-- name: PastAround :many
-- Some entries, and what was said right before and after each in the same
-- conversation, up to reach on either side, in order. nth numbers all that was
-- said there. member is the agent in the conversation it heard or said it in,
-- and topic that of the room it is about: a pass belongs to a room, and is
-- heard in the main conversation when to_main is set.
WITH past AS (
    SELECT t.seq, t.kind, COALESCE(e.occurred_at, t.known_at) AS happened, COALESCE(e.payload, t.body)->>'text' AS words, e.payload->'files' AS files, e.payload->'named' AS named, e.payload->'emoji' AS emoji, CASE e.kind WHEN 'message' THEN e.payload END AS message, e.payload ? 'whisper' AS whisper, e.payload->'forwarded_from' AS forwarded_from,
           x.member_id, e.author_id, e.kind = 'pass' AS passed, COALESCE(e.payload ? 'to_main', false) AS to_main,
           COALESCE(e.conversation_id, m.conversation_id) AS conversation_id, CASE e.kind WHEN 'pass' THEN NULL WHEN 'edited' THEN (e.payload #>> '{of,event}')::bigint ELSE e.id END AS number, COALESCE(e.kind = 'edited', false) AS edited
    FROM timeline t
    JOIN contexts x ON x.id = t.context_id
    JOIN members m ON m.id = x.member_id
    LEFT JOIN events e ON e.id = t.event_id
    WHERE t.agent_id = @agent_id AND (t.kind = 'summary' OR e.kind IN ('letter', 'message', 'edited', 'pass'))
    UNION ALL
    SELECT -e.id, 'heard', e.occurred_at, e.payload->>'text', e.payload->'files', e.payload->'named', e.payload->'emoji', CASE e.kind WHEN 'message' THEN e.payload END, e.payload ? 'whisper', e.payload->'forwarded_from', m.id, e.author_id, e.kind = 'pass', e.payload ? 'to_main', e.conversation_id, CASE e.kind WHEN 'pass' THEN NULL WHEN 'edited' THEN (e.payload #>> '{of,event}')::bigint ELSE e.id END, e.kind = 'edited'
    FROM members m JOIN deliveries d ON d.member_id = m.id JOIN events e ON e.id = d.event_id
    WHERE m.person_id = @agent_id::uuid AND d.state IN ('pending', 'unheard') AND e.kind IN ('letter', 'message', 'edited', 'pass')
), placed AS (
    SELECT p.*, row_number() OVER (PARTITION BY p.member_id ORDER BY p.happened, p.seq) AS nth FROM past p WHERE p.words <> '' OR p.files IS NOT NULL OR p.named IS NOT NULL
)
SELECT h.seq::bigint AS hit, n.seq::bigint AS seq, n.kind, n.nth, n.member_id, n.happened::timestamptz AS happened, n.words::text AS words, COALESCE(n.files, '[]')::jsonb AS files, COALESCE(n.named, '[]')::jsonb AS named, COALESCE(n.emoji, '[]')::jsonb AS emoji, COALESCE(n.message, 'null')::jsonb AS message, COALESCE(n.whisper, false)::boolean AS whisper, COALESCE(n.forwarded_from, 'null')::jsonb AS forwarded_from,
       COALESCE(a.person_id, a.coding_agent_id) AS author, EXISTS (SELECT 1 FROM person_accounts o WHERE o.person_id = a.person_id) AS by_external, COALESCE(n.passed, false)::boolean AS passed, n.to_main::boolean AS to_main, c.topic, c.id AS conversation_id, COALESCE(n.number, 0)::bigint AS number, n.edited::boolean AS edited,
       EXISTS (SELECT 1 FROM agents o WHERE o.main_conversation_id = c.id) AS main,
       outside(c.id)::text AS outside, COALESCE(a.called || CASE WHEN a.handle <> '' THEN ' (@' || a.handle || ')' ELSE '' END, '')::text AS called
FROM placed h
JOIN placed n ON n.member_id = h.member_id AND abs(n.nth - h.nth) <= @reach::bigint
JOIN conversations c ON c.id = n.conversation_id
LEFT JOIN members a ON a.id = n.author_id
WHERE h.seq = ANY(@seqs::bigint[])
ORDER BY n.happened, n.seq, h.seq;
