-- name: ListWakeRules :many
-- An agent's own rules, what counts first before the rest: the place, then the event, and
-- then who says it.
SELECT r.event, r.speaker, r.place, r.conversation_id, r.wake, COALESCE(r.quiet_seconds, 0)::integer AS quiet_seconds,
    COALESCE(r.gap_seconds, 0)::integer AS gap_seconds, COALESCE(r.max_gap_seconds, 0)::integer AS max_gap_seconds, COALESCE(c.topic, '') AS topic,
    COALESCE(outside(c.id), '')::text AS outside
FROM wake_rules r LEFT JOIN conversations c ON c.id = r.conversation_id
WHERE r.agent_id = @agent_id
ORDER BY r.conversation_id IS NULL, r.place = '', r.event = '', r.speaker = '', c.topic, r.place, r.event, r.speaker;

-- name: RulesFor :many
-- Which rule of its own counts for each agent in a conversation when something of a
-- kind happens there: the one that is most about it. None for those without one.
SELECT DISTINCT ON (m.id) m.id AS member_id, r.event, r.speaker, r.wake, COALESCE(r.quiet_seconds, 0)::integer AS quiet_seconds,
    COALESCE(r.gap_seconds, 0)::integer AS gap_seconds, COALESCE(r.max_gap_seconds, 0)::integer AS max_gap_seconds
FROM wake_rules r JOIN members m ON m.person_id = r.agent_id
WHERE m.conversation_id = @conversation_id AND r.event IN ('', @event) AND r.speaker IN ('', @speaker)
  AND (r.conversation_id = m.conversation_id OR r.conversation_id IS NULL AND r.place IN ('', @place))
ORDER BY m.id, r.conversation_id IS NULL, r.place = '', r.event = '', r.speaker = '';

-- name: PutWakeRule :exec
INSERT INTO wake_rules (agent_id, event, speaker, place, conversation_id, wake, quiet_seconds, gap_seconds, max_gap_seconds)
VALUES (@agent_id, @event, @speaker, @place, sqlc.narg(conversation_id), @wake, sqlc.narg(quiet_seconds), sqlc.narg(gap_seconds), sqlc.narg(max_gap_seconds))
ON CONFLICT (agent_id, event, speaker, place, conversation_id) DO UPDATE
SET wake = excluded.wake, quiet_seconds = excluded.quiet_seconds, gap_seconds = excluded.gap_seconds, max_gap_seconds = excluded.max_gap_seconds;

-- name: DeleteWakeRule :execrows
DELETE FROM wake_rules WHERE agent_id = @agent_id AND event = @event AND speaker = @speaker AND place = @place AND conversation_id IS NOT DISTINCT FROM sqlc.narg(conversation_id);

-- name: SetNap :exec
UPDATE agents SET nap_minutes = sqlc.narg(minutes) WHERE person_id = @agent_id;

-- name: AddListener :one
-- Whoever calls this holds the agent's timeline, so that no number is given twice.
INSERT INTO listeners (agent_id, number, member_id, event, place, conversation_id, filter, once, text, set_at)
SELECT @agent_id, COALESCE(max(l.number), 0) + 1, @member_id, @event, @place, sqlc.narg(conversation_id), sqlc.narg(filter), @once, @text, @now
FROM listeners l WHERE l.agent_id = @agent_id
RETURNING number;

-- name: ListListeners :many
SELECT sqlc.embed(l), COALESCE(c.topic, '') AS topic, COALESCE(outside(c.id), '')::text AS outside,
    EXISTS (SELECT FROM agents a WHERE a.main_conversation_id = l.conversation_id)::boolean AS main
FROM listeners l LEFT JOIN conversations c ON c.id = l.conversation_id
WHERE l.agent_id = @agent_id AND l.state = 'on'
ORDER BY l.number;

-- name: ListenersFor :many
-- Those of all agents for something that happens in a conversation, which is in a place of
-- this kind. Whether the agent is there to hear it is for the caller to say.
SELECT * FROM listeners l
WHERE l.state = 'on' AND l.event = @event
  AND (l.conversation_id = @conversation_id::uuid OR l.conversation_id IS NULL AND l.place IN ('', @place))
ORDER BY l.agent_id, l.number;

-- name: EndListener :exec
UPDATE listeners SET state = 'over' WHERE agent_id = @agent_id AND number = @number;

-- name: HeardBefore :many
-- The last that an agent was told of a kind that it can listen for, in one conversation, in
-- those of a kind or wherever it is. What it was never told is not among them, such as what was whispered to
-- another.
SELECT e.* FROM events e
JOIN members me ON me.conversation_id = e.conversation_id AND me.person_id = @agent_id::uuid
WHERE (sqlc.narg(conversation_id)::uuid IS NULL OR e.conversation_id = sqlc.narg(conversation_id)) AND e.author_id <> me.id
  AND CASE @place::text
    WHEN '' THEN true
    WHEN 'rooms' THEN outside(e.conversation_id) = '' AND NOT EXISTS (SELECT FROM agents a WHERE a.main_conversation_id = e.conversation_id)
    WHEN 'private' THEN outside(e.conversation_id) = 'private'
    WHEN 'groups' THEN outside(e.conversation_id) = 'group'
  END
  AND EXISTS (SELECT FROM deliveries d WHERE d.event_id = e.id AND d.member_id = me.id AND d.state <> 'unheard')
  AND CASE @event::text
    WHEN 'message' THEN e.kind = 'message'
    WHEN 'reaction' THEN e.kind = 'reaction'
    WHEN 'coding_agent' THEN e.kind = 'turn' OR e.kind = 'message' AND e.payload ? 'turn'
  END
ORDER BY e.id DESC LIMIT @most;

-- name: CancelListener :execrows
-- One of an agent's, or only if it set that as one member.
UPDATE listeners SET state = 'cancelled'
WHERE agent_id = @agent_id AND number = @number AND state = 'on' AND (sqlc.narg(member_id)::uuid IS NULL OR member_id = sqlc.narg(member_id));

-- name: EndListenersIn :exec
-- Of everybody, or of one agent, for what happens in a room.
UPDATE listeners SET state = 'over' WHERE conversation_id = @conversation_id::uuid AND state = 'on' AND (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id));

-- name: EndListenersOf :many
UPDATE listeners SET state = 'cancelled' WHERE agent_id = @agent_id AND state = 'on' RETURNING text;

-- name: AddWaitForUser :exec
INSERT INTO user_waits (conversation_id, request_id, secret_id, body, since) VALUES (@conversation_id, sqlc.narg(request_id), sqlc.narg(secret_id), @body, @since);

-- name: EndWaitsForUser :exec
-- The coding agent in a room goes on, and the end of its turn is not the last of it any
-- more. What it asked waits still, unless that is over too.
DELETE FROM user_waits WHERE conversation_id = @conversation_id AND (@requests::boolean OR request_id IS NULL AND secret_id IS NULL);

-- name: WaitsForUser :many
-- Since when things wait for the user, the first one first. The end of a turn does not
-- while a subagent is at work: the coding agent begins another with what that reports.
SELECT w.id, w.since FROM user_waits w
WHERE w.request_id IS NOT NULL OR w.secret_id IS NOT NULL OR NOT EXISTS (
    SELECT FROM members m JOIN coding_turns t ON t.coding_agent_id = m.coding_agent_id JOIN coding_steps s ON s.turn_id = t.id
    WHERE m.conversation_id = w.conversation_id AND s.kind = 'agent' AND s.state = 'running')
ORDER BY w.since, w.id;

-- name: TakeWaitsForUser :many
-- Whoever takes some deals with them. What was answered meanwhile waits no more.
WITH taken AS (DELETE FROM user_waits WHERE id = ANY(@ids::bigint[]) RETURNING *)
SELECT w.id, w.conversation_id, w.body, w.since FROM taken w
WHERE (w.request_id IS NULL OR EXISTS (SELECT FROM coding_requests r WHERE r.id = w.request_id AND r.state = 'waiting'))
  AND (w.secret_id IS NULL OR EXISTS (SELECT FROM secret_requests r WHERE r.id = w.secret_id AND r.state = 'open'))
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
