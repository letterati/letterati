-- name: ListWakeRules :many
-- An agent's own rules, what counts first before the rest: the place, and then the
-- event.
SELECT r.event, r.place, r.conversation_id, r.wake, COALESCE(r.quiet_seconds, 0)::integer AS quiet_seconds, COALESCE(c.topic, '') AS topic,
    COALESCE(outside(c.id), '')::text AS outside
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

-- name: AddWaitForUser :exec
INSERT INTO user_waits (conversation_id, request_id, body, since) VALUES (@conversation_id, sqlc.narg(request_id), @body, @since);

-- name: EndWaitsForUser :exec
-- The coding agent in a room goes on, and the end of its turn is not the last of it any
-- more. What it asked waits still, unless that is over too.
DELETE FROM user_waits WHERE conversation_id = @conversation_id AND (@requests::boolean OR request_id IS NULL);

-- name: WaitsForUser :many
-- Since when things wait for the user, the first one first. The end of a turn does not
-- while a subagent is at work: the coding agent begins another with what that reports.
SELECT w.id, w.since FROM user_waits w
WHERE w.request_id IS NOT NULL OR NOT EXISTS (
    SELECT FROM members m JOIN coding_turns t ON t.coding_agent_id = m.coding_agent_id JOIN coding_steps s ON s.turn_id = t.id
    WHERE m.conversation_id = w.conversation_id AND s.kind = 'agent' AND s.state = 'running')
ORDER BY w.since, w.id;

-- name: TakeWaitsForUser :many
-- Whoever takes some deals with them. What was answered meanwhile waits no more.
WITH taken AS (DELETE FROM user_waits WHERE id = ANY(@ids::bigint[]) RETURNING *)
SELECT w.id, w.conversation_id, w.body, w.since FROM taken w
WHERE w.request_id IS NULL OR EXISTS (SELECT FROM coding_requests r WHERE r.id = w.request_id AND r.state = 'waiting')
ORDER BY w.since, w.id;

-- name: TellsOfAgentless :one
-- Who tells the user of the rooms without an agent: of those that may see these
-- (AgentlessRooms) and hear something now, the one the user spoke to last.
SELECT a.person_id FROM agents a
WHERE a.sees_agentless_rooms AND a.awake_at IS NOT NULL AND a.dormant_since IS NULL AND a.goodbye_at IS NULL
ORDER BY (
    SELECT max(e.id) FROM events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id
    WHERE e.conversation_id = a.main_conversation_id AND e.kind IN ('letter', 'message') AND p.kind = 'user'
) DESC NULLS LAST, a.awake_at, a.person_id LIMIT 1;

-- name: LastHeardIn :one
-- The last message in a room that is not an agent's own, with who said it.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user
FROM events e JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.conversation_id = @conversation_id AND e.kind = 'message' AND m.person_id IS DISTINCT FROM @agent_id::uuid
ORDER BY e.id DESC LIMIT 1;
