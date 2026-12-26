-- name: InsertEvent :one
INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz)
VALUES (@request_id, @kind, @conversation_id, @author_id, @payload, @occurred_at, @tz)
ON CONFLICT (request_id) DO NOTHING
RETURNING id;

-- name: RewriteEvent :exec
UPDATE events SET payload = @payload, occurred_at = @occurred_at, tz = @tz WHERE request_id = @request_id;

-- name: HasEvent :one
SELECT EXISTS (SELECT FROM events WHERE request_id = @request_id);

-- name: MessageIn :one
-- One of the messages in a conversation, for a reply to it.
SELECT * FROM events WHERE id = @id AND conversation_id = @conversation_id::uuid AND kind IN ('letter', 'message');

-- name: LastEvent :one
SELECT COALESCE(max(id), 0)::bigint FROM events;

-- name: EventsAfter :many
-- With who wrote each, a person or a coding agent. This and the next are what
-- the user is shown: how an agent's command ended, and what it reminded itself
-- of, heard from a program or was told of its messaging accounts, its Spaces, its links, itself, a goodbye and who
-- may talk with it, is for that agent alone, and a coding agent's turn is shown by itself.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM events e LEFT JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.id > @after AND e.kind NOT IN ('command', 'turn', 'reminder', 'program', 'im', 'rebuilt', 'changed', 'forward', 'goodbye', 'access')
ORDER BY e.id
LIMIT @most;

-- name: EventsBefore :many
-- The latest first; before is 0 for the end of the conversation.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM events e LEFT JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.conversation_id = @conversation_id AND (@before::bigint = 0 OR e.id < @before) AND e.kind NOT IN ('command', 'turn', 'reminder', 'program', 'im', 'rebuilt', 'changed', 'forward', 'goodbye', 'access')
ORDER BY e.id DESC
LIMIT @most;

-- name: Deliver :exec
INSERT INTO deliveries (event_id, member_id, wakes) VALUES (@event_id, @member_id, @wakes);

-- name: Inbox :many
SELECT sqlc.embed(e), d.wakes, COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM deliveries d
JOIN events e ON e.id = d.event_id
LEFT JOIN members m ON m.id = e.author_id
LEFT JOIN persons p ON p.id = m.person_id
WHERE d.member_id = @member_id AND d.state = 'pending'
ORDER BY e.id;

-- name: MarkSeen :exec
UPDATE deliveries SET state = 'seen' WHERE member_id = @member_id AND event_id = ANY(@event_ids::bigint[]);

-- name: ShelveDeliveries :execrows
-- What a member has not seen is no reason any more to do anything: some of it, or
-- all when none is named.
UPDATE deliveries SET wakes = false
WHERE member_id = @member_id AND state = 'pending' AND wakes AND (sqlc.narg(event_ids)::bigint[] IS NULL OR event_id = ANY(sqlc.narg(event_ids)::bigint[]));

-- name: ShelveDeliveriesIn :execrows
-- The same for everybody in a conversation. Unless it is everything, some things
-- stay a reason to wake: a reminder, the end of a command, what a program told an
-- agent, and what the user or somebody from outside said while nobody whom it was to wake has seen it: that
-- another read it in passing does not count. A coding agent has seen what its
-- process was given, though that has not said so yet.
UPDATE deliveries d SET wakes = false FROM members m, events e
WHERE m.id = d.member_id AND m.conversation_id = @conversation_id AND e.id = d.event_id AND d.state = 'pending' AND d.wakes
  AND (@everything::boolean OR e.kind NOT IN ('reminder', 'command', 'program') AND NOT (
    e.kind IN ('letter', 'message', 'nudge')
    AND EXISTS (SELECT FROM members a JOIN persons p ON p.id = a.person_id WHERE a.id = e.author_id AND p.kind IN ('user', 'external'))
    AND NOT EXISTS (SELECT FROM deliveries o WHERE o.event_id = e.id AND o.wakes AND o.state IN ('seen', 'handled'))
    AND NOT EXISTS (SELECT FROM deliveries o JOIN members t ON t.id = o.member_id JOIN coding_agents c ON c.id = t.coding_agent_id
        WHERE o.event_id = e.id AND o.wakes AND c.process_id <> '' AND c.state->'given' ? split_part(e.request_id, ':', 2))));

-- name: HandleSeenIn :execrows
-- What the agents in a conversation were at is over.
UPDATE deliveries d SET state = 'handled' FROM members m
WHERE m.id = d.member_id AND m.conversation_id = @conversation_id AND m.person_id IS NOT NULL AND d.state = 'seen'
  AND EXISTS (SELECT FROM wakes w WHERE w.member_id = m.id);

-- name: LeaveUnheard :exec
-- What an agent has not seen by the time that it parts from the user is not handed
-- to it any more, but for what became of itself, its Spaces, its links, its messaging accounts
-- and who may talk with it: that holds when they meet again. What it has seen is over.
UPDATE deliveries d SET state = CASE d.state WHEN 'seen' THEN 'handled' ELSE 'unheard' END
FROM events e, members m
WHERE e.id = d.event_id AND m.id = d.member_id AND m.person_id = @person_id::uuid
  AND (d.state = 'seen' OR d.state = 'pending' AND e.kind NOT IN ('im', 'rebuilt', 'changed', 'forward', 'access'));

-- name: CountUnheardPrograms :one
-- How much programs told an agent that it has not seen, wherever it is.
SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = d.member_id
WHERE m.person_id = @person_id::uuid AND d.state = 'pending' AND e.kind = 'program';

-- name: MarkHandled :exec
UPDATE deliveries SET state = 'handled' WHERE member_id = @member_id AND state = 'seen';

-- name: ScheduleWake :exec
-- Another reason puts the wake off to due_at, but not past max_wait after
-- the first one. A wake that is due already may be going on, and one that
-- waits for longer waits for something else, such as another try: then what
-- comes now is the first reason.
INSERT INTO wakes (member_id, due_at, since) VALUES (@member_id, @due_at, @now)
ON CONFLICT (member_id) DO UPDATE
SET since = CASE WHEN wakes.due_at <= @now OR wakes.since + make_interval(secs => @max_wait_secs::float8) <= @now THEN @now ELSE wakes.since END,
    due_at = LEAST(excluded.due_at, make_interval(secs => @max_wait_secs::float8)
        + CASE WHEN wakes.due_at <= @now OR wakes.since + make_interval(secs => @max_wait_secs::float8) <= @now THEN @now ELSE wakes.since END);

-- name: BringWake :exec
-- One that comes earlier takes this reason along. One that is due already may
-- be going on, and stays due: a core that starts again goes on with it.
INSERT INTO wakes (member_id, due_at, since) VALUES (@member_id, @due_at, @now)
ON CONFLICT (member_id) DO UPDATE SET due_at = LEAST(wakes.due_at, excluded.due_at);

-- name: HasWake :one
-- Whether a member still has something to do: whoever stops it takes that away.
SELECT EXISTS (SELECT FROM wakes WHERE member_id = @member_id);

-- name: ListWakes :many
-- Every wake begins here, whatever it is for. So this is the one place where
-- those that are dormant are left out: theirs wait until they are back. One that is
-- saying goodbye wakes in its main conversation alone.
SELECT sqlc.embed(w), m.conversation_id
FROM wakes w
JOIN members m ON m.id = w.member_id
JOIN agents a ON a.person_id = m.person_id
WHERE a.dormant_since IS NULL AND (a.goodbye_at IS NULL OR m.conversation_id = a.main_conversation_id)
ORDER BY w.due_at, w.member_id;

-- name: Reasons :many
-- What a member has not seen and has to wake for, and whether the user did it, or
-- somebody from outside.
SELECT e.id, e.kind, e.conversation_id, e.occurred_at, COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM deliveries d
JOIN events e ON e.id = d.event_id
LEFT JOIN members m ON m.id = e.author_id
LEFT JOIN persons p ON p.id = m.person_id
WHERE d.member_id = @member_id AND d.state = 'pending' AND d.wakes
ORDER BY e.id;

-- name: DelayWake :exec
UPDATE wakes SET due_at = @due_at, since = @now WHERE member_id = @member_id;

-- name: HurryWakes :execrows
-- Agents that failed try again now and not later.
UPDATE wakes w SET due_at = @now, since = @now
FROM members m
WHERE m.id = w.member_id AND m.problem IS NOT NULL AND w.due_at > @now;

-- name: HurryWakesOf :exec
-- The same for one agent, wherever it is.
UPDATE wakes w SET due_at = @now, since = @now
FROM members m
WHERE m.id = w.member_id AND m.person_id = @person_id::uuid AND m.problem IS NOT NULL AND w.due_at > @now;

-- name: DropWakesOfAgent :exec
DELETE FROM wakes w USING members m WHERE m.id = w.member_id AND m.person_id = @person_id::uuid;

-- name: DropWake :exec
DELETE FROM wakes WHERE member_id = @member_id;

-- name: ListQuiet :many
-- The agents that rest and have not taken a nap since the user last said
-- something in their main conversation, with that and the time of the last
-- thing either of them said. That the user stopped one is nothing they said.
SELECT m.id AS member_id, heard.id AS heard_id, last.occurred_at AS since
FROM agents a
JOIN members m ON m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id
CROSS JOIN LATERAL (
    SELECT e.occurred_at FROM events e WHERE e.conversation_id = a.main_conversation_id AND e.kind NOT IN ('command', 'reminder', 'program', 'im', 'rebuilt', 'named', 'changed', 'forward', 'access', 'replaced') ORDER BY e.id DESC LIMIT 1
) last
CROSS JOIN LATERAL (
    SELECT e.id FROM events e WHERE e.conversation_id = a.main_conversation_id AND e.author_id <> m.id AND e.kind NOT IN ('named', 'stopped') ORDER BY e.id DESC LIMIT 1
) heard
WHERE a.awake_at IS NOT NULL AND a.dormant_since IS NULL AND a.goodbye_at IS NULL AND m.problem IS NULL
  AND NOT EXISTS (SELECT 1 FROM wakes w WHERE w.member_id = m.id)
  AND NOT EXISTS (SELECT 1 FROM events n WHERE n.request_id = 'nap:' || m.id || ':' || heard.id);
