-- name: ListWakeRules :many
-- An agent's own rules, what counts first before the rest: the place, and then the
-- event.
SELECT r.event, r.place, r.conversation_id, r.wake, COALESCE(r.quiet_seconds, 0)::integer AS quiet_seconds, COALESCE(c.topic, '') AS topic,
    EXISTS (SELECT 1 FROM private_chats o WHERE o.conversation_id = c.id) AS private
FROM wake_rules r LEFT JOIN conversations c ON c.id = r.conversation_id
WHERE r.agent_id = @agent_id
ORDER BY r.conversation_id IS NULL, r.place = '', r.event = '', c.topic, r.place, r.event;

-- name: RulesFor :many
-- Which rule of its own counts for each agent in a conversation when something of a
-- kind happens there: the one that is most about it. None for those without one.
SELECT DISTINCT ON (m.id) m.id AS member_id, r.wake, COALESCE(r.quiet_seconds, 0)::integer AS quiet_seconds
FROM wake_rules r JOIN members m ON m.person_id = r.agent_id
WHERE m.conversation_id = @conversation_id AND r.event IN ('', @event)
  AND (r.conversation_id = m.conversation_id OR r.conversation_id IS NULL AND r.place IN ('', @place))
ORDER BY m.id, r.conversation_id IS NULL, r.place = '', r.event = '';

-- name: PutWakeRule :exec
INSERT INTO wake_rules (agent_id, event, place, conversation_id, wake, quiet_seconds)
VALUES (@agent_id, @event, @place, sqlc.narg(conversation_id), @wake, sqlc.narg(quiet_seconds))
ON CONFLICT (agent_id, event, place, conversation_id) DO UPDATE SET wake = excluded.wake, quiet_seconds = excluded.quiet_seconds;

-- name: DeleteWakeRule :execrows
DELETE FROM wake_rules WHERE agent_id = @agent_id AND event = @event AND place = @place AND conversation_id IS NOT DISTINCT FROM sqlc.narg(conversation_id);

-- name: SetNap :exec
UPDATE agents SET nap_minutes = sqlc.narg(minutes) WHERE person_id = @agent_id;

-- name: AddAwait :one
-- Whoever calls this holds the agent's timeline, so that no number is given twice.
INSERT INTO awaits (agent_id, number, member_id, conversation_id, quiet_seconds, due_at, every, text, until_at, set_at)
SELECT @agent_id, COALESCE(max(a.number), 0) + 1, @member_id, @conversation_id, sqlc.narg(quiet_seconds), sqlc.narg(due_at), @every, @text, sqlc.narg(until_at), @now
FROM awaits a WHERE a.agent_id = @agent_id
RETURNING *;

-- name: ListAwaits :many
SELECT sqlc.embed(a), c.topic FROM awaits a JOIN conversations c ON c.id = a.conversation_id
WHERE a.agent_id = @agent_id AND a.state = 'waiting'
ORDER BY a.number;

-- name: AwaitsDue :many
-- Of all agents, those that come true or are given up by some time. As with
-- reminders, those of one that is dormant wait, and nothing is due any more for one
-- that is saying goodbye.
SELECT a.agent_id, a.number, LEAST(a.due_at, a.until_at)::timestamptz AS due_at FROM awaits a JOIN agents g ON g.person_id = a.agent_id
WHERE a.state = 'waiting' AND LEAST(a.due_at, a.until_at) <= @by::timestamptz AND g.dormant_since IS NULL AND g.goodbye_at IS NULL
ORDER BY 3, a.agent_id, a.number;

-- name: HoldAwait :one
SELECT * FROM awaits WHERE agent_id = @agent_id AND number = @number FOR UPDATE;

-- name: AwaitsStop :many
-- Those that wait for the coding agent in a room to stop.
SELECT * FROM awaits WHERE conversation_id = @conversation_id AND state = 'waiting' AND quiet_seconds IS NULL
ORDER BY agent_id, number FOR UPDATE;

-- name: PutOffAwaits :exec
-- Somebody said something in a room. What an agent says itself does not count for
-- it, or one that waits every time would wake for its own words for ever.
UPDATE awaits a SET due_at = (@now::timestamptz) + a.quiet_seconds * interval '1 second'
FROM members m
WHERE m.id = @by AND a.conversation_id = @conversation_id AND a.state = 'waiting' AND a.quiet_seconds IS NOT NULL AND m.person_id IS DISTINCT FROM a.agent_id;

-- name: MeetAwait :exec
-- One that comes true every time waits on.
UPDATE awaits SET met = met + 1, due_at = NULL, state = CASE WHEN every THEN state ELSE 'over' END WHERE agent_id = @agent_id AND number = @number;

-- name: EndAwait :exec
UPDATE awaits SET state = @state WHERE agent_id = @agent_id AND number = @number;

-- name: EndAwaitsIn :exec
-- Of everybody, or of one agent, in a room.
UPDATE awaits SET state = 'over' WHERE conversation_id = @conversation_id AND state = 'waiting' AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id));

-- name: EndAwaitsOf :many
UPDATE awaits SET state = 'cancelled' WHERE agent_id = @agent_id AND state = 'waiting' RETURNING text;

-- name: LastHeardIn :one
-- The last message in a room that is not an agent's own, with who said it.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user
FROM events e JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.conversation_id = @conversation_id AND e.kind = 'message' AND m.person_id IS DISTINCT FROM @agent_id::uuid
ORDER BY e.id DESC LIMIT 1;
