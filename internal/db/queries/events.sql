-- name: InsertEvent :one
-- The user's own zone goes before the one a page or a platform says they are in.
INSERT INTO events (request_id, kind, conversation_id, author_id, payload, occurred_at, tz, because_of)
VALUES (@request_id, @kind, @conversation_id, @author_id, @payload, @occurred_at, COALESCE((SELECT home_time_zone FROM persons WHERE persons.kind = 'user'), @tz::text), sqlc.narg(because_of))
ON CONFLICT (request_id) DO NOTHING
RETURNING id;

-- name: RewriteEvent :exec
UPDATE events SET payload = @payload, occurred_at = @occurred_at, tz = COALESCE((SELECT home_time_zone FROM persons WHERE persons.kind = 'user'), @tz::text) WHERE request_id = @request_id;

-- name: HasEvent :one
SELECT EXISTS (SELECT FROM events WHERE request_id = @request_id);

-- name: MessageIn :one
-- One of the messages in a conversation, for a reply to it.
SELECT * FROM events WHERE id = @id AND conversation_id = @conversation_id::uuid AND kind IN ('letter', 'message');

-- name: EventByID :one
SELECT * FROM events WHERE id = @id;

-- name: WhereSaid :one
-- The conversation of a message, whichever that is.
SELECT conversation_id::uuid AS conversation_id FROM events WHERE id = @id AND conversation_id IS NOT NULL AND kind IN ('letter', 'message');

-- name: MayFind :one
SELECT may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)::boolean AS found FROM events e WHERE e.id = @event_id;

-- name: ReactionsOn :many
-- What everybody has on some messages now: the last reaction of each, but for those that a
-- platform did not take, before which what was there still is. Whoever was the first to
-- put something there comes first.
SELECT * FROM (
    SELECT DISTINCT ON (r.message, r.author_id) r.*, (min(r.id) OVER (PARTITION BY r.message, r.author_id))::bigint AS first
    FROM (
        SELECT e.id, e.author_id, (e.payload #>> '{of,event}')::bigint AS message, COALESCE(m.person_id, '00000000-0000-0000-0000-000000000000')::uuid AS author,
            COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(e.payload->'emoji', '[]')::jsonb AS emoji,
            COALESCE(e.payload->'pictures', '[]')::jsonb AS pictures, (e.payload ? 'via')::boolean AS elsewhere
        FROM events e LEFT JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
        WHERE e.kind = 'reaction' AND (e.payload #>> '{of,event}')::bigint = ANY(@messages::bigint[])
          AND NOT EXISTS (SELECT 1 FROM im_outgoing o WHERE o.event_id = e.id AND o.state = 'failed')
    ) r
    ORDER BY r.message, r.author_id, r.id DESC
) now
WHERE now.emoji <> '[]'
ORDER BY now.message, now.first;

-- name: ReactionsBy :many
-- What a member has done about its reactions on a message, the latest first, but for what
-- a platform did not take.
SELECT * FROM events e
WHERE e.kind = 'reaction' AND (e.payload #>> '{of,event}')::bigint = @message::bigint AND e.author_id = @author_id::uuid
  AND NOT EXISTS (SELECT 1 FROM im_outgoing o WHERE o.event_id = e.id AND o.state = 'failed')
ORDER BY e.id DESC LIMIT 200;

-- name: LastEdits :many
-- What some messages say since they were last edited, for those that ever were.
SELECT DISTINCT ON ((payload #>> '{of,event}')::bigint) (payload #>> '{of,event}')::bigint AS message, payload
FROM events WHERE kind = 'edited' AND (payload #>> '{of,event}')::bigint = ANY(@messages::bigint[])
ORDER BY (payload #>> '{of,event}')::bigint, id DESC;

-- name: EditsOf :many
-- How a message was edited, the latest first, and whether any agent was told of that.
SELECT sqlc.embed(e), EXISTS (SELECT FROM deliveries d WHERE d.event_id = e.id)::boolean AS told
FROM events e WHERE e.kind = 'edited' AND (e.payload #>> '{of,event}')::bigint = @message::bigint
ORDER BY e.id DESC LIMIT 200;

-- name: ToldOf :many
-- The members that were told of an event, or will be when they wake.
SELECT member_id FROM deliveries WHERE event_id = @event_id;

-- name: HoldToldOf :one
-- Holds the timelines of the agents that will be told of an event, so that none takes it in
-- meanwhile. It is false when one of them is being written: nobody waits for that, since
-- whoever writes one may wait for a lock of whoever asks.
WITH told AS (SELECT DISTINCT m.person_id FROM deliveries d JOIN members m ON m.id = d.member_id WHERE d.event_id = @event_id AND m.person_id IS NOT NULL),
held AS (SELECT a.person_id FROM agents a WHERE a.person_id IN (SELECT person_id FROM told) FOR NO KEY UPDATE SKIP LOCKED)
SELECT ((SELECT count(*) FROM held) = (SELECT count(*) FROM told))::boolean;

-- name: IsTakenIn :one
-- Whether any agent has an event before it, or had.
SELECT (EXISTS (SELECT FROM deliveries d WHERE d.event_id = @event_id AND d.state IN ('seen', 'handled'))
    OR EXISTS (SELECT FROM timeline t WHERE t.event_id = @event_id::bigint))::boolean;

-- name: SetPayload :exec
UPDATE events SET payload = @payload WHERE id = @id;

-- name: LastEvent :one
SELECT COALESCE(max(id), 0)::bigint FROM events;

-- name: EventsAfter :many
-- With who wrote each, a person or a coding agent. This and the next are what
-- the user is shown: how an agent's command ended, and what it reminded itself
-- of, heard from a program or was told of its messaging accounts, its Spaces, its links, itself, a goodbye, who
-- may talk with it, its groups, what it waited for and what waits for the user, is for that agent alone, and a coding agent's turn is shown by itself.
-- That a reaction did not get to a platform is the exception: it is not on the message then,
-- and whoever has that open has to see it go.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM events e LEFT JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.id > @after AND (e.kind NOT IN ('command', 'turn', 'reminder', 'program', 'await', 'listener', 'away', 'im', 'rebuilt', 'changed', 'profile', 'avatar', 'forward', 'terminal', 'goodbye', 'access', 'group')
  OR e.kind = 'im' AND e.payload->>'what' = 'not_reacted')
ORDER BY e.id
LIMIT @most;

-- name: EventsBefore :many
-- The latest first; before is 0 for the end of the conversation. Reactions and
-- edits are not among them: they belong to the message that they are about (ReactionsOn,
-- LastEdits). Nor is what became of a secret that was asked for, which is shown where that
-- was asked (SecretsByID).
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(p.kind = 'user', false)::boolean AS by_user, COALESCE(p.kind = 'external', false)::boolean AS by_external
FROM events e LEFT JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.conversation_id = @conversation_id AND (@before::bigint = 0 OR e.id < @before) AND e.kind NOT IN ('reaction', 'edited', 'secret_settled', 'command', 'turn', 'reminder', 'program', 'await', 'listener', 'away', 'im', 'rebuilt', 'changed', 'profile', 'avatar', 'forward', 'terminal', 'goodbye', 'access', 'group')
ORDER BY e.id DESC
LIMIT @most;

-- name: Deliver :exec
INSERT INTO deliveries (event_id, member_id, wakes, due_at, quiet_seconds, latest_at, slow_for, gap_seconds)
VALUES (@event_id, @member_id, @wakes, sqlc.narg(due_at), sqlc.narg(quiet_seconds), sqlc.narg(latest_at), sqlc.narg(slow_for), sqlc.narg(gap_seconds));

-- name: LastSlow :one
-- The last thing that a member was to wake for at intervals, of what one rule is for: when
-- it was to, how long after the one before, whether that is still to come, and whether a
-- person has said something where the member is since.
SELECT d.due_at::timestamptz AS due_at, d.gap_seconds::integer AS gap_seconds, (d.state = 'pending' AND d.wakes)::boolean AS waiting, EXISTS (
    SELECT FROM events e JOIN members a ON a.id = e.author_id JOIN persons p ON p.id = a.person_id
    WHERE e.conversation_id = (SELECT m.conversation_id FROM members m WHERE m.id = d.member_id) AND e.id > d.event_id
      AND e.kind IN ('message', 'nudge', 'removed') AND p.kind IN ('user', 'external'))::boolean AS spoken
FROM deliveries d
WHERE d.member_id = @member_id AND d.slow_for = @slow_for::text
ORDER BY d.event_id DESC LIMIT 1;

-- name: Inbox :many
-- counted_for is as in Reasons. later says that it comes at intervals and is not due yet,
-- and calls that the member is to wake for it now, and by no rule for intervals.
SELECT sqlc.embed(e), d.wakes, COALESCE(m.person_id, m.coding_agent_id) AS author, COALESCE(counted_for(e.id, d.member_id), '00000000-0000-0000-0000-000000000000')::uuid AS counted_for,
    (d.wakes AND d.slow_for IS NOT NULL AND d.due_at > @now::timestamptz)::boolean AS later,
    (d.wakes AND d.slow_for IS NULL AND COALESCE(d.due_at <= @now::timestamptz, true))::boolean AS calls
FROM deliveries d
JOIN events e ON e.id = d.event_id
LEFT JOIN members m ON m.id = e.author_id
WHERE d.member_id = @member_id AND d.state = 'pending'
ORDER BY e.id;

-- name: NextCall :one
-- When the first is due of what calls in Inbox, or of what somebody says among that; no row
-- when there is none.
SELECT COALESCE(d.due_at, e.occurred_at)::timestamptz AS due_at
FROM deliveries d JOIN events e ON e.id = d.event_id
WHERE d.member_id = @member_id AND d.state = 'pending' AND d.wakes AND d.slow_for IS NULL
  AND (NOT @said::boolean OR e.kind IN ('message', 'nudge'))
ORDER BY d.due_at NULLS FIRST LIMIT 1;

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
-- agent, what an agent waited for, what the user entered for it, and what they or somebody from outside said
-- while nobody whom it was to wake has seen it: that another read it in passing does
-- not count. A coding agent has seen what its process was given, though that has not
-- said so yet.
UPDATE deliveries d SET wakes = false FROM members m, events e
WHERE m.id = d.member_id AND m.conversation_id = @conversation_id AND e.id = d.event_id AND d.state = 'pending' AND d.wakes
  AND (@everything::boolean OR NOT (e.kind IN ('reminder', 'command', 'program', 'await', 'listener') OR e.kind = 'secret_settled' AND m.person_id IS NOT NULL) AND NOT (
    e.kind IN ('letter', 'message', 'nudge', 'secret_settled')
    AND EXISTS (SELECT FROM members a JOIN persons p ON p.id = a.person_id WHERE a.id = e.author_id AND p.kind IN ('user', 'external'))
    AND NOT EXISTS (SELECT FROM deliveries o WHERE o.event_id = e.id AND o.wakes AND o.state IN ('seen', 'handled'))
    AND NOT EXISTS (SELECT FROM deliveries o JOIN members t ON t.id = o.member_id JOIN coding_agents c ON c.id = t.coding_agent_id
        WHERE o.event_id = e.id AND o.wakes AND c.process_id <> '' AND c.state->'given' ? split_part(e.request_id, ':', 2))));

-- name: HandleSeenIn :execrows
-- What the agents in a conversation but one were at is over.
UPDATE deliveries d SET state = 'handled' FROM members m
WHERE m.id = d.member_id AND m.conversation_id = @conversation_id AND m.person_id IS NOT NULL AND m.id <> @but AND d.state = 'seen'
  AND EXISTS (SELECT FROM pending_wakes w WHERE w.member_id = m.id);

-- name: LeaveUnheard :exec
-- What an agent has not seen by the time that it parts from the user is not handed
-- to it any more, but for what became of itself, the user's profile, the avatars, its Spaces, its links, its messaging accounts
-- its groups and who may talk with it: that holds when they meet again. What it has seen is over.
UPDATE deliveries d SET state = CASE d.state WHEN 'seen' THEN 'handled' ELSE 'unheard' END
FROM events e, members m
WHERE e.id = d.event_id AND m.id = d.member_id AND m.person_id = @person_id::uuid
  AND (d.state = 'seen' OR d.state = 'pending' AND e.kind NOT IN ('im', 'rebuilt', 'changed', 'profile', 'avatar', 'forward', 'terminal', 'access', 'invited', 'group'));

-- name: CountUnheardPrograms :one
-- How much programs told an agent that it has not seen, wherever it is.
SELECT count(*) FROM deliveries d JOIN events e ON e.id = d.event_id JOIN members m ON m.id = d.member_id
WHERE m.person_id = @person_id::uuid AND d.state = 'pending' AND e.kind = 'program';

-- name: MarkHandled :exec
UPDATE deliveries SET state = 'handled' WHERE member_id = @member_id AND state = 'seen';

-- name: PutOff :exec
-- More has come of what waits until it is quiet for as long.
UPDATE deliveries SET due_at = LEAST(@due_at, latest_at)
WHERE member_id = @member_id AND state = 'pending' AND wakes AND quiet_seconds = @quiet_seconds::integer AND due_at > @now;

-- name: SettleWake :exec
-- A member wakes for the first of what it has not seen and has to wake for. Whatever it
-- has seen that is not over yet means that it is awake, or tries again: that is
-- never put off.
INSERT INTO pending_wakes (member_id, due_at)
SELECT d.member_id, min(d.due_at) FROM deliveries d
WHERE d.member_id = @member_id AND d.state = 'pending' AND d.wakes GROUP BY d.member_id
ON CONFLICT (member_id) DO UPDATE SET due_at = CASE
    WHEN EXISTS (SELECT FROM deliveries o WHERE o.member_id = @member_id AND o.state = 'seen') THEN LEAST(pending_wakes.due_at, excluded.due_at)
    ELSE excluded.due_at END;

-- name: BringWake :exec
-- One that comes earlier stays.
INSERT INTO pending_wakes (member_id, due_at) VALUES (@member_id, @due_at)
ON CONFLICT (member_id) DO UPDATE SET due_at = LEAST(pending_wakes.due_at, excluded.due_at);

-- name: HasWake :one
-- Whether a member still has something to do: whoever stops it takes that away.
SELECT EXISTS (SELECT FROM pending_wakes WHERE member_id = @member_id);

-- name: ListWakes :many
-- Every wake begins here, whatever it is for. So this is the one place where
-- those that are dormant are left out: theirs wait until they are back. One that is
-- saying goodbye wakes in its main conversation alone.
SELECT w.*
FROM pending_wakes w
JOIN members m ON m.id = w.member_id
JOIN agents a ON a.person_id = m.person_id
WHERE a.dormant_since IS NULL AND (a.goodbye_at IS NULL OR m.conversation_id = a.main_conversation_id)
ORDER BY w.due_at, w.member_id;

-- name: Reasons :many
-- What a member has not seen and has to wake for, and when. counted_for is the member whose
-- wakes it counts among when somebody from outside is behind it.
SELECT COALESCE(d.due_at, e.occurred_at)::timestamptz AS due_at, COALESCE(counted_for(e.id, d.member_id), '00000000-0000-0000-0000-000000000000')::uuid AS counted_for
FROM deliveries d
JOIN events e ON e.id = d.event_id
WHERE d.member_id = @member_id AND d.state = 'pending' AND d.wakes
ORDER BY e.id;

-- name: CountedFor :one
-- The member whose wakes an event that is to wake a member counts among, as in Reasons.
SELECT COALESCE(counted_for(@event_id::bigint, @member_id::uuid), '00000000-0000-0000-0000-000000000000')::uuid;

-- name: DelayWake :exec
UPDATE pending_wakes SET due_at = @due_at WHERE member_id = @member_id;

-- name: HurryWakes :execrows
-- Agents that failed try again now and not later.
UPDATE pending_wakes w SET due_at = @now
FROM members m
WHERE m.id = w.member_id AND m.problem IS NOT NULL AND w.due_at > @now;

-- name: HurryWakesOf :exec
-- The same for one agent, wherever it is.
UPDATE pending_wakes w SET due_at = @now
FROM members m
WHERE m.id = w.member_id AND m.person_id = @person_id::uuid AND m.problem IS NOT NULL AND w.due_at > @now;

-- name: DropWakesOfAgent :exec
DELETE FROM pending_wakes w USING members m WHERE m.id = w.member_id AND m.person_id = @person_id::uuid;

-- name: DropWake :exec
DELETE FROM pending_wakes WHERE member_id = @member_id;

-- name: ListQuiet :many
-- The agents that rest and have not taken a nap since the user last said
-- something in their main conversation, with that and when they may, counted from the
-- last thing either of them said. That the user stopped one is nothing they said, and
-- neither is a reaction or an edit.
SELECT m.id AS member_id, heard.id AS heard_id, (last.occurred_at + make_interval(mins => a.nap_minutes))::timestamptz AS due_at
FROM agents a
JOIN members m ON m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id
CROSS JOIN LATERAL (
    SELECT e.occurred_at FROM events e WHERE e.conversation_id = a.main_conversation_id AND e.kind NOT IN ('command', 'reminder', 'program', 'await', 'listener', 'away', 'im', 'rebuilt', 'named', 'changed', 'profile', 'avatar', 'forward', 'terminal', 'access', 'invited', 'group', 'replaced', 'reaction', 'edited') ORDER BY e.id DESC LIMIT 1
) last
CROSS JOIN LATERAL (
    SELECT e.id FROM events e WHERE e.conversation_id = a.main_conversation_id AND e.author_id <> m.id AND e.kind NOT IN ('named', 'stopped', 'invited', 'reaction', 'edited') ORDER BY e.id DESC LIMIT 1
) heard
WHERE a.nap_minutes IS NOT NULL AND a.awake_at IS NOT NULL AND a.dormant_since IS NULL AND a.goodbye_at IS NULL AND m.problem IS NULL
  AND NOT EXISTS (SELECT 1 FROM pending_wakes w WHERE w.member_id = m.id)
  AND NOT EXISTS (SELECT 1 FROM events n WHERE n.request_id = 'nap:' || m.id || ':' || heard.id);
