-- name: AddReminder :one
-- Whoever calls this holds the agent's timeline, so that no number is given
-- twice.
INSERT INTO reminders (agent_id, number, member_id, preset, text, repeat, first_at, until, time_zone, due_at, set_at)
SELECT @agent_id, COALESCE(max(r.number), 0) + 1, @member_id, @preset, @text, @repeat, @first_at, sqlc.narg(until), @time_zone, @due_at, @now
FROM reminders r WHERE r.agent_id = @agent_id
RETURNING number;

-- name: ListReminders :many
-- An agent's reminders with the conversation each was set in, or only those that it
-- set as one member: those that are
-- pending, the next one first, or those that are over, the latest first.
SELECT sqlc.embed(r), c.id AS conversation_id, c.topic, EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id) AS main,
    EXISTS (SELECT 1 FROM private_chats o WHERE o.conversation_id = c.id) AS private
FROM reminders r JOIN members m ON m.id = r.member_id JOIN conversations c ON c.id = m.conversation_id
WHERE r.agent_id = @agent_id AND (r.state <> 'pending') = @over::boolean AND (sqlc.narg(member_id)::uuid IS NULL OR r.member_id = sqlc.narg(member_id))
ORDER BY r.ended_at DESC, CASE WHEN r.state = 'pending' THEN r.due_at END, r.number DESC
LIMIT @most;

-- name: RemindersDue :many
-- Of all agents, those that are due by some time. Those of one that is dormant
-- are when it is back, and nothing is due any more for one that is saying goodbye.
SELECT r.agent_id, r.number, r.member_id, r.due_at FROM reminders r JOIN agents a ON a.person_id = r.agent_id
WHERE r.state = 'pending' AND r.due_at <= @by::timestamptz AND a.dormant_since IS NULL AND a.goodbye_at IS NULL
ORDER BY r.due_at, r.agent_id, r.number;

-- name: HoldReminder :one
SELECT * FROM reminders WHERE agent_id = @agent_id AND number = @number FOR UPDATE;

-- name: MoveReminder :exec
UPDATE reminders SET due_at = @due_at WHERE agent_id = @agent_id AND number = @number;

-- name: EndReminder :exec
UPDATE reminders SET state = @state, ended_at = @now::timestamptz WHERE agent_id = @agent_id AND number = @number;

-- name: CancelReminders :many
-- All that an agent set for itself and that are still to come.
UPDATE reminders SET state = 'cancelled', ended_at = @now::timestamptz WHERE agent_id = @agent_id AND state = 'pending' AND NOT preset
RETURNING *;

-- name: HoldPreset :one
SELECT * FROM reminders WHERE agent_id = @agent_id AND preset AND state = 'pending' FOR UPDATE;

-- name: AgentsWithoutPreset :many
-- Those that woke for the first time before there were reminders, in their main
-- conversations.
SELECT a.person_id AS agent_id, m.id AS member_id, p.created_at
FROM agents a
JOIN persons p ON p.id = a.person_id
JOIN members m ON m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id
WHERE a.awake_at IS NOT NULL AND NOT EXISTS (SELECT 1 FROM reminders r WHERE r.agent_id = a.person_id AND r.preset);

-- name: UntoldPreset :one
-- When an agent that got its daily reminder as it woke for the first time comes
-- to it, until the user has been told. Those that got it later say nothing.
SELECT r.due_at FROM reminders r JOIN agents a ON a.person_id = r.agent_id
WHERE r.agent_id = @agent_id AND r.preset AND r.state = 'pending' AND r.set_at = a.awake_at
  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.request_id = @request_id);
