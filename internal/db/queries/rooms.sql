-- name: OpenRoom :execrows
INSERT INTO conversations (id, topic, created_at, opened_from) VALUES (@id, @topic, @now, sqlc.narg(opened_from)) ON CONFLICT (id) DO NOTHING;

-- name: GetConversation :one
-- outside is what kind of conversation with people from outside it is, and empty when it is
-- none. shut says that whom a private chat is with is not to talk there now.
SELECT sqlc.embed(c), EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id) AS main, outside(c.id)::text AS outside,
    COALESCE(NOT (o.access = 'allowed' OR o.access = '' AND a.private_open), false)::boolean AS shut
FROM conversations c LEFT JOIN private_chats o ON o.conversation_id = c.id LEFT JOIN agents a ON a.person_id = o.agent_id
WHERE c.id = @id;

-- name: Join :one
-- One that was there before is the same member again.
INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES (@id, @conversation_id, @person_id::uuid, @now)
ON CONFLICT (conversation_id, person_id) DO UPDATE SET left_at = NULL
RETURNING id;

-- name: JoinCoding :exec
INSERT INTO members (id, conversation_id, coding_agent_id, joined_at) VALUES (@id, @conversation_id, @coding_agent_id::uuid, @now);

-- name: Leave :exec
UPDATE members SET left_at = @now::timestamptz, problem = NULL WHERE id = @id;

-- name: SetRecipient :exec
UPDATE conversations SET recipient_id = @recipient_id::uuid WHERE id = @id;

-- name: PlaceRoom :execrows
-- Once: none when the room has a place in a Space that is still there, or when the
-- Space is gone.
UPDATE conversations c SET space_id = s.id, space_name = s.name, directory = @directory
FROM spaces s WHERE c.id = @id AND c.space_id IS NULL AND s.id = @space_id::uuid;

-- name: PlacesOfRooms :many
-- Where some rooms work, those that have a place. space_id is that of no Space any
-- more once it was deleted.
SELECT c.id, c.space_id, COALESCE(s.name, c.space_name)::text AS space_name, c.directory
FROM conversations c LEFT JOIN spaces s ON s.id = c.space_id
WHERE c.id = ANY(@ids::uuid[]) AND c.directory <> '';

-- name: SetTopic :exec
UPDATE conversations SET topic = @topic WHERE id = @id;

-- name: SetArchived :exec
UPDATE conversations SET archived_at = COALESCE(archived_at, @now::timestamptz), pinned = false WHERE id = @id;

-- name: SetPinned :exec
UPDATE conversations SET pinned = @pinned WHERE id = @id;

-- name: Reopen :exec
-- The user said something there, or has put it back on the list.
UPDATE conversations SET archived_at = NULL WHERE id = @id AND archived_at IS NOT NULL;

-- name: DropWakesOf :execrows
-- Nobody but one wakes in a conversation any more, nor tries again, but for what is still
-- a reason to.
DELETE FROM pending_wakes w USING members m
WHERE m.id = w.member_id AND m.conversation_id = @conversation_id AND m.id <> @but
  AND NOT EXISTS (SELECT FROM deliveries d WHERE d.member_id = m.id AND d.state = 'pending' AND d.wakes);

-- name: SettleWakesOf :exec
-- Those who still wake there wake when it is time for what is left. Whoever is to try
-- again does so when that is due.
UPDATE pending_wakes w SET due_at = d.due_at
FROM members m
JOIN LATERAL (SELECT min(due_at) AS due_at FROM deliveries WHERE member_id = m.id AND state = 'pending' AND wakes) d ON d.due_at IS NOT NULL
WHERE m.id = w.member_id AND m.conversation_id = @conversation_id AND m.problem IS NULL;

-- name: ClearProblemsOf :exec
-- Whoever still wakes there is still to try again.
UPDATE members m SET problem = NULL
WHERE conversation_id = @conversation_id AND problem IS NOT NULL AND NOT EXISTS (SELECT FROM pending_wakes w WHERE w.member_id = m.id);

-- name: Standing :many
-- Whether members are in their conversation, whether they are agents that nothing
-- wakes there, and the last event that ended what they were doing there: 0 when none
-- did. One that archived the room goes on with that. One that is saying goodbye is
-- awake for that in its main conversation alone.
SELECT m.id, (m.left_at IS NULL)::boolean AS present,
    (a.dormant_since IS NOT NULL OR a.goodbye_at IS NOT NULL AND m.conversation_id <> a.main_conversation_id)::boolean AS dormant,
    COALESCE(last.id, 0)::bigint AS halted, COALESCE(last.kind = 'paused', false)::boolean AS paused
FROM members m
LEFT JOIN agents a ON a.person_id = m.person_id
LEFT JOIN LATERAL (
    SELECT e.id, e.kind FROM events e
    WHERE e.conversation_id = m.conversation_id AND e.kind IN ('stopped', 'removed', 'paused', 'parted')
      AND (e.kind = 'stopped' AND e.payload->>'but' IS DISTINCT FROM m.id::text OR e.kind = 'removed' AND e.payload->>'member' = m.id::text OR e.kind IN ('paused', 'parted') AND e.payload->>'agent' = m.person_id::text)
    ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE m.id = ANY(@ids::uuid[]);

-- name: CountPasses :one
-- How often an agent told itself something in one of two conversations from the other. A
-- pass is an event of the room that it goes to or, to the main conversation, comes from.
SELECT count(*) FROM events e JOIN members m ON m.id = e.author_id
WHERE e.kind = 'pass' AND NOT e.payload ? 'out' AND m.person_id = @agent_id::uuid AND e.occurred_at > @since
  AND ARRAY[e.conversation_id::text, COALESCE(e.payload->'other'->>'id', @main::text)] <@ ARRAY[@one::text, @other::text];

-- name: RemovedBy :one
-- Who took a member out of its conversation, the last time.
SELECT author_id FROM events
WHERE conversation_id = @conversation_id AND kind = 'removed' AND payload->>'member' = @member::text ORDER BY id DESC LIMIT 1;

-- name: CountUnnamed :one
-- How many messages before an event the user has said there that name nobody:
-- those that are for everybody, and all from when there was only one to hear them.
SELECT count(*) FROM events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id
WHERE e.conversation_id = @conversation_id AND e.id < @before AND e.kind = 'message' AND p.kind = 'user' AND NOT e.payload ? 'to';

-- name: CountAgentsWords :one
-- How much agents have said in a room since the user last did, nudged one of them or
-- took one out, or since somebody from outside last said something, up to an event:
-- messages, where several that one said at once are one, what an agent told
-- itself from its main conversation, and turns of a coding agent that ended
-- without a word. And whether one is there.
SELECT count(*), EXISTS (SELECT 1 FROM members c WHERE c.conversation_id = @conversation_id AND c.coding_agent_id IS NOT NULL AND c.left_at IS NULL) AS coding
FROM events e
WHERE e.conversation_id = @conversation_id AND e.id <= @upto
  AND (e.kind IN ('message', 'turn') OR e.kind = 'pass' AND NOT e.payload ? 'to_main' AND NOT e.payload ? 'out')
  AND NOT e.payload ? 'continues'
  AND e.id > COALESCE((
    SELECT max(u.id) FROM events u JOIN members m ON m.id = u.author_id JOIN persons p ON p.id = m.person_id
    WHERE u.conversation_id = @conversation_id AND u.kind IN ('message', 'nudge', 'removed') AND p.kind IN ('user', 'external')
  ), 0);

-- name: CountOpened :one
-- How many rooms an agent has opened since the user last said anything to
-- anybody, or nudged one. A room's first message is recorded as "open:" and who opened it,
-- when there are other agents in it.
SELECT count(*) FROM events e
WHERE e.request_id LIKE 'open:' || @agent_id::uuid || ':%'
  AND e.id > COALESCE((
    SELECT max(u.id) FROM events u JOIN members m ON m.id = u.author_id JOIN persons p ON p.id = m.person_id
    WHERE p.kind = 'user' AND u.kind IN ('letter', 'message', 'nudge')
  ), 0);

-- name: ListPeople :many
-- The user, and the agents in the order they woke for the first time. dormant are
-- also those the user has said goodbye to, which parted tells. Somebody from outside is nobody
-- to meet outside of their own private chats.
SELECT p.id, p.kind, p.name, COALESCE(a.handle, '')::text AS handle, COALESCE(a.about, '')::text AS about, (a.awake_at IS NOT NULL)::boolean AS awake,
    (a.dormant_since IS NOT NULL OR a.goodbye_at IS NOT NULL)::boolean AS dormant, (a.goodbye_at IS NOT NULL)::boolean AS parted
FROM persons p LEFT JOIN agents a ON a.person_id = p.id
WHERE p.kind <> 'external'
ORDER BY p.kind <> 'user', a.awake_at, p.created_at, p.id;

-- name: ListRooms :many
-- Those opened last come first, whatever is said in them, and of those that are archived
-- the ones archived last. unread is how much the user has not read, last_message the event
-- of what was said last, or 0, and next_at when the next wake there is due: the year 1, Go's zero, when none is.
-- Nobody waits for one that is dormant, or is saying goodbye.
SELECT sqlc.embed(c), COALESCE(last.occurred_at, c.created_at)::timestamptz AS last_at, COALESCE(last.id, 0)::bigint AS last_message,
    (SELECT count(*) FROM events e
     WHERE e.conversation_id = c.id AND e.id > COALESCE(u.read_event_id, 0)
       AND e.kind = 'message' AND e.author_id IS DISTINCT FROM u.id)::integer AS unread,
    COALESCE((SELECT min(w.due_at) FROM pending_wakes w JOIN members m ON m.id = w.member_id JOIN agents a ON a.person_id = m.person_id
     WHERE m.conversation_id = c.id AND a.dormant_since IS NULL AND a.goodbye_at IS NULL), '0001-01-01 00:00:00+00')::timestamptz AS next_at
FROM conversations c
JOIN persons you ON you.kind = 'user'
JOIN members u ON u.conversation_id = c.id AND u.person_id = you.id
LEFT JOIN LATERAL (
    SELECT e.id, e.occurred_at FROM events e WHERE e.conversation_id = c.id AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE NOT EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id)
  AND outside(c.id) = ''
  AND (c.archived_at IS NOT NULL) = @archived::boolean
ORDER BY c.archived_at DESC, c.created_at DESC, c.id DESC;

-- name: ArchivedStanding :one
-- What there is to see to in the rooms that are archived, all together: how much the user
-- has not read, whether a coding agent is still at work, and whether one waits for them.
SELECT COALESCE(sum((SELECT count(*) FROM events e
        WHERE e.conversation_id = c.id AND e.id > COALESCE(u.read_event_id, 0)
          AND e.kind = 'message' AND e.author_id IS DISTINCT FROM u.id)), 0)::integer AS unread,
    COALESCE(bool_or(EXISTS (SELECT FROM members m JOIN coding_turns t ON t.coding_agent_id = m.coding_agent_id
        WHERE m.conversation_id = c.id AND (t.state = 'running'
            OR EXISTS (SELECT FROM coding_steps s WHERE s.turn_id = t.id AND s.state = 'running' AND s.kind = 'agent')))), false)::boolean AS working,
    COALESCE(bool_or(EXISTS (SELECT FROM members m JOIN coding_requests r ON r.coding_agent_id = m.coding_agent_id
        WHERE m.conversation_id = c.id AND r.state = 'waiting')), false)::boolean AS waiting
FROM conversations c
JOIN persons you ON you.kind = 'user'
JOIN members u ON u.conversation_id = c.id AND u.person_id = you.id
WHERE c.archived_at IS NOT NULL AND outside(c.id) = '';

-- name: RoomsOf :many
-- The rooms an agent is in, those with the latest talk first.
SELECT sqlc.embed(c), m.id AS member_id, COALESCE(last.occurred_at, c.created_at)::timestamptz AS last_at
FROM members m
JOIN conversations c ON c.id = m.conversation_id
LEFT JOIN LATERAL (
    SELECT e.id, e.occurred_at FROM events e WHERE e.conversation_id = c.id AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE m.person_id = @person_id::uuid AND m.left_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id)
  AND outside(c.id) = ''
ORDER BY last.id DESC NULLS LAST, c.id;

-- name: AgentlessRooms :many
-- The rooms that an agent may read and join without being in them, those with the latest
-- talk first: none unless the user lets it, and then those in which no agent is now. Who
-- was there before does not matter, so that one that was taken out may come back. The main
-- conversation of an agent, its private chats and groups are no such rooms, whoever is still
-- in them. This is the only place that says so.
SELECT sqlc.embed(c), COALESCE(last.occurred_at, c.created_at)::timestamptz AS last_at
FROM conversations c
LEFT JOIN LATERAL (
    SELECT e.id, e.occurred_at FROM events e WHERE e.conversation_id = c.id AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE EXISTS (SELECT FROM agents a WHERE a.person_id = @agent_id::uuid AND a.sees_agentless_rooms)
  AND NOT EXISTS (SELECT FROM members m JOIN agents a ON a.person_id = m.person_id WHERE m.conversation_id = c.id AND m.left_at IS NULL)
  AND NOT EXISTS (SELECT FROM agents a WHERE a.main_conversation_id = c.id)
  AND outside(c.id) = ''
ORDER BY last.id DESC NULLS LAST, c.id;

-- name: History :many
-- What happened in a conversation before an event, the latest first; before
-- is 0 for the end. What another agent told itself, was reminded of or heard from
-- a program, and how its commands ended, is not for this one, nor what did not arrive elsewhere or which model answers, and
-- whom the user nudged is for nobody but that one, who was told then. A reaction is nothing
-- that was said, and is told only as it happens; an edit is seen by what its message says. With missed_by
-- it is only what was said without that member, or was not handed to it because the user had said goodbye.
-- What the user and another agent whisper to each other is for those two alone.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author
FROM events e LEFT JOIN members m ON m.id = e.author_id
WHERE e.conversation_id = @conversation_id AND (@before::bigint = 0 OR e.id < @before)
  AND e.kind NOT IN ('nudge', 'im', 'replaced', 'group', 'reaction', 'edited') AND (e.kind NOT IN ('pass', 'command', 'reminder', 'program', 'await', 'listener') OR m.person_id = @agent_id::uuid)
  AND may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)
  AND (sqlc.narg(missed_by)::uuid IS NULL OR e.kind IN ('message', 'turn') AND e.author_id <> sqlc.narg(missed_by)
    AND NOT EXISTS (SELECT 1 FROM deliveries d WHERE d.event_id = e.id AND d.member_id = sqlc.narg(missed_by) AND d.state <> 'unheard'))
ORDER BY e.id DESC
LIMIT @most;

-- name: Unseen :many
-- How many messages of others each member of some conversations has not seen. Those
-- that have seen everything are left out.
SELECT m.conversation_id, COALESCE(m.person_id, m.coding_agent_id)::uuid AS who, count(*)::integer AS count
FROM members m JOIN deliveries d ON d.member_id = m.id AND d.state = 'pending' JOIN events e ON e.id = d.event_id
WHERE m.conversation_id = ANY(@ids::uuid[]) AND m.left_at IS NULL AND e.kind = 'message' AND e.author_id IS DISTINCT FROM m.id
GROUP BY m.id;

-- name: IsNudged :one
-- Whether the user has nudged a member that has not seen it yet, and may still
-- wake for it.
SELECT EXISTS (SELECT FROM deliveries d JOIN events e ON e.id = d.event_id
    WHERE d.member_id = @member_id AND d.state = 'pending' AND d.wakes AND e.kind = 'nudge');

-- name: WhoMembersAre :many
-- As persons or coding agents.
SELECT m.id, COALESCE(m.person_id, m.coding_agent_id)::uuid AS who, (m.coding_agent_id IS NOT NULL)::boolean AS coding, COALESCE(p.kind = 'user', false)::boolean AS is_user
FROM members m LEFT JOIN persons p ON p.id = m.person_id WHERE m.id = ANY(@ids::uuid[]);

-- name: PlacesOf :many
-- Where an agent is and the user may look: its main conversation and the rooms
-- it is in that are not archived. Its private chats and groups are no rooms: they stay
-- whatever becomes of the agent, and there may be very many.
SELECT m.conversation_id FROM members m JOIN conversations c ON c.id = m.conversation_id
WHERE m.person_id = @person_id::uuid AND m.left_at IS NULL AND c.archived_at IS NULL
  AND outside(c.id) = ''
ORDER BY c.created_at, c.id;

-- name: AllPlacesOf :many
-- Every room an agent is in, archived or not, and whether anybody is there besides
-- it and the user.
SELECT m.conversation_id, EXISTS (
    SELECT 1 FROM members o LEFT JOIN persons p ON p.id = o.person_id
    WHERE o.conversation_id = m.conversation_id AND o.left_at IS NULL AND o.id <> m.id AND p.kind IS DISTINCT FROM 'user'
) AS others
FROM members m JOIN conversations c ON c.id = m.conversation_id
WHERE m.person_id = @person_id::uuid AND m.left_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.main_conversation_id = c.id)
  AND outside(c.id) = ''
ORDER BY c.created_at, c.id;

-- name: LastParting :one
-- What was written down in an agent's main conversation when it last parted from
-- the user.
SELECT e.payload FROM events e JOIN agents a ON a.main_conversation_id = e.conversation_id
WHERE a.person_id = @agent_id AND e.kind = 'parted'
ORDER BY e.id DESC LIMIT 1;

-- name: MainMember :one
-- An agent in its main conversation.
SELECT m.id FROM agents a JOIN members m ON m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id
WHERE a.person_id = @agent_id;

-- name: AgentsSaid :many
-- What the agents who are there said in a conversation aloud, the latest first, and whom
-- they named. What was said at once counts as one. A question with so much said after it
-- is no longer waited for.
SELECT m.id AS member, a.person_id, COALESCE(e.payload->'to', '[]')::jsonb AS named
FROM events e
JOIN members m ON m.id = e.author_id AND m.left_at IS NULL
JOIN agents a ON a.person_id = m.person_id
WHERE e.conversation_id = @conversation_id AND e.kind = 'message' AND NOT e.payload ? 'whisper' AND NOT e.payload ? 'continues'
ORDER BY e.id DESC
LIMIT 300;

-- name: UntitledRoom :one
-- What the user said first in a room they opened, as long as nobody has given it a name, and
-- the language of an agent, if there is one with that id.
SELECT COALESCE(e.payload->>'text', '')::text AS text, COALESCE((SELECT a.language FROM agents a WHERE a.person_id = @agent_id::uuid), '')::text AS language
FROM events e
WHERE e.conversation_id = @id AND e.request_id = @request_id::text
  AND NOT EXISTS (SELECT FROM events r WHERE r.conversation_id = e.conversation_id AND r.kind = 'renamed');

-- name: IsRenamed :one
SELECT EXISTS (SELECT FROM events WHERE conversation_id = @id::uuid AND kind = 'renamed');
