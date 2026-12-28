-- name: CountToldUser :one
-- How much agents said to the user in their main conversations between two events.
-- What is said in a room or in a private chat makes no sound, nor does what a device of
-- theirs was told of.
SELECT count(*) FROM events e
JOIN agents a ON a.main_conversation_id = e.conversation_id
JOIN members m ON m.id = e.author_id AND m.person_id = a.person_id
WHERE e.id > @after AND e.id <= @upto AND e.kind = 'message'
  AND NOT EXISTS (SELECT 1 FROM pushes q WHERE q.event_id = e.id AND q.attempts > 0);

-- name: AskedOfUser :many
-- What coding agents wait for the user to approve.
SELECT id FROM coding_requests WHERE state = 'waiting';

-- name: CodingWork :many
-- How it stands with what the coding agents do: the last turn of each that ever had
-- one, or could not begin one, and how that ended; whether it is at work still, itself
-- or a subagent, for a command that goes on in the background is no work; and how and
-- when the last subagent of that turn ended. unbegun_event_id is the last thing the
-- user said for which it could not even begin a turn, or 0.
SELECT c.id, (v.archived_at IS NOT NULL)::boolean AS archived, COALESCE(t.id, '00000000-0000-0000-0000-000000000000')::uuid AS turn_id, COALESCE(t.state, '')::text AS turn_state,
    COALESCE(t.asked_by_user, false)::boolean AS asked_by_user, COALESCE(t.ended_at, '0001-01-01 00:00:00+00')::timestamptz AS turn_ended_at,
    (COALESCE(t.state, '') = 'running' OR EXISTS (
        SELECT FROM coding_turns o JOIN coding_steps s ON s.turn_id = o.id
        WHERE o.coding_agent_id = c.id AND s.kind = 'agent' AND s.state = 'running'))::boolean AS at_work,
    COALESCE(sub.state, '')::text AS subagent_state, COALESCE(sub.ended_at, '0001-01-01 00:00:00+00')::timestamptz AS subagent_ended_at,
    CASE WHEN c.problem IS NULL THEN 0 ELSE COALESCE((
        SELECT max(e.id) FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members b ON b.id = e.author_id JOIN persons p ON p.id = b.person_id
        WHERE d.member_id = m.id AND d.state = 'pending' AND d.wakes AND p.kind = 'user'), 0) END::bigint AS unbegun_event_id
FROM coding_agents c
JOIN members m ON m.coding_agent_id = c.id
JOIN conversations v ON v.id = m.conversation_id
LEFT JOIN LATERAL (SELECT * FROM coding_turns l WHERE l.coding_agent_id = c.id ORDER BY l.started_at DESC LIMIT 1) t ON true
LEFT JOIN LATERAL (
    SELECT s.ended_at, s.state FROM coding_steps s
    WHERE s.turn_id = t.id AND s.kind = 'agent' AND s.ended_at IS NOT NULL ORDER BY s.ended_at DESC LIMIT 1
) sub ON true
WHERE m.left_at IS NULL AND (t.id IS NOT NULL OR c.problem IS NOT NULL);
