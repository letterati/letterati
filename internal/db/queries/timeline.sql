-- name: OpenContext :one
SELECT * FROM contexts WHERE member_id = @member_id AND closed_at IS NULL;

-- name: CloseContext :exec
UPDATE contexts SET closed_at = @now::timestamptz WHERE member_id = @member_id AND closed_at IS NULL;

-- name: CreateContext :exec
INSERT INTO contexts (id, member_id, follows, system, room, skills, skills_known, public_memory, memory, seen, tools, created_at)
VALUES (@id, @member_id, @follows, @system, @room, @skills, @skills_known, @public_memory, @memory, @seen, @tools, @now);

-- name: SetSkillsKnown :exec
UPDATE contexts SET skills_known = @skills_known WHERE id = @id;

-- name: SeenInContext :one
SELECT seen FROM contexts WHERE id = @id;

-- name: SetSeenInContext :exec
UPDATE contexts SET seen = @seen WHERE id = @id;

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

-- name: CallsWithin :many
-- What is known of the calls that the program made which a step ran with the call at a place
-- in it, in the order in which that was written down.
SELECT body FROM timeline
WHERE agent_id = @agent_id AND seq > @step::bigint AND kind = 'called'
  AND (body->>'step')::bigint = @step::bigint AND (body->>'place')::integer = @place::integer
ORDER BY seq;

-- name: EventsByID :many
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM events e LEFT JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.id = ANY(@ids::bigint[]);

-- name: HasSaid :one
-- Whether a member has said exactly this, to the same or as a whisper, aloud or with files
-- of the same names and sizes, in its conversation since it last
-- heard something there. The same agent may be awake elsewhere, and what it
-- says and hears in that place counts there.
WITH here AS (
    SELECT t.seq, t.kind, t.event_id FROM timeline t JOIN contexts c ON c.id = t.context_id
    WHERE t.agent_id = @agent_id AND c.member_id = @member_id AND t.kind IN ('said', 'heard')
)
SELECT EXISTS (
    SELECT 1 FROM here h JOIN events e ON e.id = h.event_id
    WHERE h.kind = 'said' AND e.payload->>'text' = @text::text AND (e.payload ? 'whisper') = @whisper::boolean
      AND COALESCE(e.payload->'files'->0->>'voice' = 'said', false) = @aloud::boolean
      AND (@aloud::boolean OR COALESCE((SELECT jsonb_agg(jsonb_build_array(f->'name', f->'size')) FROM jsonb_array_elements(e.payload->'files') f), '[]') = @files::jsonb)
      AND h.seq > (SELECT COALESCE(max(o.seq), 0) FROM here o WHERE o.kind = 'heard')
);

-- name: UserZone :one
-- The zone that times are told to an agent in: the one the user lives in, or until they
-- have said that, the one they last were in as far as anybody knows; empty when nobody
-- does.
SELECT COALESCE((SELECT home_time_zone FROM persons WHERE kind = 'user'), (
    SELECT e.tz FROM events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id
    WHERE p.kind = 'user' AND e.tz <> '' ORDER BY e.id DESC LIMIT 1
), '')::text;

-- name: TimelineAfter :many
-- The entries that an agent has of a conversation behind one of them, the oldest first, for
-- the user to look at. Two are never among them. The result of a call that said something:
-- what was said is. And that a call in a program has begun: what came of it is.
SELECT sqlc.embed(t), m.id AS member_id, m.conversation_id
FROM timeline t JOIN contexts c ON c.id = t.context_id JOIN members m ON m.id = c.member_id
WHERE t.agent_id = @agent_id AND t.seq > @after AND m.conversation_id = @conversation_id
  AND NOT (t.kind = 'result' AND t.body->>'name' = 'say' AND NOT t.body ? 'error')
  AND NOT (t.kind = 'called' AND t.body ? 'open')
ORDER BY t.seq
LIMIT @most;

-- name: TimelineDown :many
-- Where the entries of an agent before one of them are from, the newest first.
SELECT t.seq, m.id AS member_id, m.conversation_id
FROM timeline t JOIN contexts c ON c.id = t.context_id JOIN members m ON m.id = c.member_id
WHERE t.agent_id = @agent_id AND t.seq < @before
  AND (sqlc.narg(conversation_id)::uuid IS NULL OR m.conversation_id = sqlc.narg(conversation_id))
ORDER BY t.seq DESC
LIMIT @most;

-- name: TimelineUp :many
-- The same behind one of them, the oldest first.
SELECT t.seq, m.id AS member_id, m.conversation_id
FROM timeline t JOIN contexts c ON c.id = t.context_id JOIN members m ON m.id = c.member_id
WHERE t.agent_id = @agent_id AND t.seq > @after
  AND (sqlc.narg(conversation_id)::uuid IS NULL OR m.conversation_id = sqlc.narg(conversation_id))
ORDER BY t.seq
LIMIT @most;

-- name: TimelineEntries :many
-- Some entries, whatever they are.
SELECT sqlc.embed(t), m.id AS member_id, m.conversation_id
FROM timeline t JOIN contexts c ON c.id = t.context_id JOIN members m ON m.id = c.member_id
WHERE t.agent_id = @agent_id AND t.seq = ANY(@seqs::bigint[])
ORDER BY t.seq;

-- name: TimelineAt :one
-- The last entry an agent had at a time; 0 when it had none.
SELECT COALESCE((SELECT seq FROM timeline WHERE agent_id = @agent_id AND known_at <= @at ORDER BY seq DESC LIMIT 1), 0)::bigint;

-- name: TimelineSpan :one
-- Where to read from and how far, to know the wakes of a member whole that some
-- entries belong to. Each ends with a step that called nothing. What comes behind
-- such a step may still belong to it, so it begins behind the last but one before
-- first, where 0 is the beginning, and goes through the second from last on. A step that was cut may have been taken again, so
-- none of these counts here, and neither does a silent one, whose results still follow.
--
-- What a program calls in the background belongs to the wake that ran it, whatever has come
-- between: of such a call this begins at that wake, and of one that ran a program it goes on
-- until the last of these.
WITH own AS NOT MATERIALIZED (
    SELECT t.seq, t.kind, (t.kind = 'step' AND NOT t.body ?| ARRAY['calls', 'cut']) AS ends, CASE t.kind WHEN 'called' THEN (t.body->>'step')::bigint END AS ran_in
    FROM timeline t JOIN contexts c ON c.id = t.context_id
    WHERE t.agent_id = @agent_id AND c.member_id = @member_id
), asked AS MATERIALIZED (
    SELECT LEAST(@first::bigint, (SELECT min(o.ran_in) FROM own o WHERE o.kind = 'called' AND o.seq BETWEEN @first::bigint AND @last::bigint)) AS first,
        COALESCE((SELECT o.seq FROM own o WHERE o.seq >= @last::bigint AND o.ends ORDER BY o.seq LIMIT 1), 9223372036854775807) AS over
), begun AS MATERIALIZED (
    SELECT COALESCE((SELECT o.seq FROM own o WHERE o.seq < (SELECT first FROM asked) AND o.ends ORDER BY o.seq DESC LIMIT 1 OFFSET 1), 0) AS behind
), called AS MATERIALIZED (
    SELECT GREATEST(@last::bigint, (
        SELECT max(t.seq) FROM timeline t JOIN contexts c ON c.id = t.context_id
        WHERE t.agent_id = @agent_id AND c.member_id = @member_id AND t.kind = 'called'
          AND (t.body->>'step')::bigint > (SELECT behind FROM begun) AND (t.body->>'step')::bigint <= (SELECT over FROM asked)
    )) AS last
)
SELECT (SELECT behind FROM begun)::bigint AS behind, COALESCE((
    SELECT o.seq FROM own o WHERE o.seq >= (SELECT last FROM called) AND o.ends ORDER BY o.seq LIMIT 1 OFFSET 1
), 9223372036854775807)::bigint AS through;

-- name: TimelineMarks :many
-- What tells where the wakes of a member begin and end. wakes says that an event
-- was a reason to wake, and failed that a call was. Words that were kept back once are none
-- of those: see timeline.Result.Held. ran_in is the step whose program made a call.
SELECT t.seq, t.kind, t.known_at, t.event_id, COALESCE(d.wakes, false)::boolean AS wakes,
    (t.body ? 'calls' AND NOT t.body ? 'silent')::boolean AS goes_on, (t.body ? 'cut')::boolean AS cut, COALESCE(t.body->>'call_id', '')::text AS call_id,
    COALESCE(CASE t.kind WHEN 'called' THEN (t.body->>'step')::bigint END, 0)::bigint AS ran_in,
    (t.kind IN ('result', 'called') AND t.body ? 'error' AND NOT starts_with(COALESCE(t.body->>'text', ''), '{"error":"said_meanwhile"'))::boolean AS failed
FROM timeline t JOIN contexts c ON c.id = t.context_id
LEFT JOIN deliveries d ON d.event_id = t.event_id AND d.member_id = c.member_id
WHERE t.agent_id = @agent_id AND c.member_id = @member_id AND t.seq > @behind AND t.seq <= @through
ORDER BY t.seq;

-- name: Halts :many
-- When the user ended whatever a member was doing, from a time on, and whether
-- that was by pausing it.
SELECT e.occurred_at, (e.kind = 'paused')::boolean AS paused
FROM events e JOIN members m ON m.conversation_id = e.conversation_id
WHERE m.id = @member_id AND e.kind IN ('stopped', 'removed', 'paused', 'parted') AND e.occurred_at >= @since
  AND (e.kind = 'stopped' OR e.kind = 'removed' AND e.payload->>'member' = m.id::text OR e.kind IN ('paused', 'parted') AND e.payload->>'agent' = m.person_id::text)
ORDER BY e.id;

-- name: WakeOf :one
-- Whether a member is still to rest, and whether it does so for now: it could not
-- go on and tries again, or the agent is dormant, or is saying goodbye elsewhere.
SELECT (a.dormant_since IS NOT NULL OR a.goodbye_at IS NOT NULL AND m.conversation_id <> a.main_conversation_id OR m.problem IS NOT NULL AND w.due_at > @now)::boolean AS waits
FROM pending_wakes w JOIN members m ON m.id = w.member_id JOIN agents a ON a.person_id = m.person_id
WHERE w.member_id = @member_id;

-- name: AwakeIn :many
-- The conversations an agent was ever awake in, the latest first.
SELECT v.id, v.topic, outside(v.id)::text AS outside
FROM members m JOIN conversations v ON v.id = m.conversation_id
CROSS JOIN LATERAL (SELECT max(c.created_at) AS at FROM contexts c WHERE c.member_id = m.id) last
WHERE m.person_id = @agent_id::uuid AND last.at IS NOT NULL
ORDER BY last.at DESC, v.id;

-- name: LatestStep :one
-- The last step of an agent in the conversations it has with the user, without what came
-- of it. A timeline is as long as an agent has lived, so this looks only into the context
-- that each conversation has now, and the one before it, since a new one has no step yet.
SELECT t.seq, t.known_at, t.context_id, (t.body - '{text,reasoning,calls,now,sent}'::text[])::jsonb AS body
FROM members m JOIN contexts c ON c.member_id = m.id AND c.closed_at IS NULL
CROSS JOIN LATERAL (
    SELECT s.* FROM timeline s WHERE s.context_id IN (c.id, c.follows) AND s.kind = 'step' ORDER BY s.seq DESC LIMIT 1
) t
WHERE m.person_id = @agent_id::uuid AND outside(m.conversation_id) = ''
ORDER BY t.seq DESC LIMIT 1;

-- name: LatestStepOf :one
-- The same of an agent in one conversation, where it is this member. In an archived room
-- the last context stays the one that it has.
SELECT (t.body - '{text,reasoning,calls,now,sent}'::text[])::jsonb AS body
FROM contexts c CROSS JOIN LATERAL (
    SELECT s.* FROM timeline s WHERE s.context_id IN (c.id, c.follows) AND s.kind = 'step' ORDER BY s.seq DESC LIMIT 1
) t
WHERE c.member_id = @member_id AND c.closed_at IS NULL;

-- name: StandInSince :one
-- The first of the steps in a row, up to the last one of a context, that another model
-- took in the place of the first of the list. It goes back from context to context, and
-- no further than to the last step that the first one took.
WITH RECURSIVE back AS (
    SELECT c.id, c.follows, (SELECT max(t.seq) FROM timeline t WHERE t.context_id = c.id AND t.kind = 'step' AND NOT t.body ? 'for') AS itself
    FROM contexts c WHERE c.id = @context_id
    UNION ALL
    SELECT c.id, c.follows, (SELECT max(t.seq) FROM timeline t WHERE t.context_id = c.id AND t.kind = 'step' AND NOT t.body ? 'for')
    FROM back b JOIN contexts c ON c.id = b.follows WHERE b.itself IS NULL
)
SELECT t.seq, t.known_at FROM back b JOIN timeline t ON t.context_id = b.id AND t.kind = 'step'
WHERE t.seq > COALESCE((SELECT max(itself) FROM back), 0)
ORDER BY t.seq LIMIT 1;
