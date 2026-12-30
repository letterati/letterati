-- name: PutExternal :one
-- Somebody who is not the user, by what their platform knows them by.
WITH known AS (SELECT o.person_id FROM person_accounts o WHERE o.platform = @platform AND o.account = @account),
     made AS (INSERT INTO persons (id, kind, name, created_at) SELECT @id::uuid, 'external', '', @now WHERE NOT EXISTS (SELECT 1 FROM known) RETURNING id),
     named AS (INSERT INTO person_accounts (person_id, platform, account) SELECT made.id, @platform, @account FROM made RETURNING person_id)
SELECT person_id FROM known UNION ALL SELECT person_id FROM named;

-- name: PrivateWith :one
-- What an agent has with somebody, by what their platform knows them by.
SELECT sqlc.embed(c), v.topic, a.private_open FROM private_chats c
JOIN person_accounts o ON o.person_id = c.person_id JOIN conversations v ON v.id = c.conversation_id JOIN agents a ON a.person_id = c.agent_id
WHERE c.agent_id = @agent_id AND o.platform = @platform AND o.account = @account;

-- name: PrivateChat :one
SELECT sqlc.embed(c), v.topic, a.private_open FROM private_chats c
JOIN conversations v ON v.id = c.conversation_id JOIN agents a ON a.person_id = c.agent_id
WHERE c.conversation_id = @conversation_id;

-- name: OpenPrivate :exec
INSERT INTO private_chats (conversation_id, agent_id, person_id, platform, platform_name, peer_id, handle, last_heard_at)
VALUES (@conversation_id, @agent_id, @person_id, @platform, @platform_name, @peer_id, @handle, @now);

-- name: HeardPrivate :exec
UPDATE private_chats SET platform_name = @platform_name, peer_id = @peer_id, handle = @handle, last_heard_at = GREATEST(last_heard_at, @now) WHERE conversation_id = @conversation_id;

-- name: ListPrivate :many
-- An agent's private chats that are open, or those that are not, or just one chat of
-- any agent: those where something was said last come first. next_at is as in
-- ListRooms, and so is unread, but that what the agent was not told counts for
-- nothing: it was refused. noted says that the agent keeps something about the external person.
SELECT sqlc.embed(c), v.topic, a.private_open, COALESCE(last.occurred_at, c.last_heard_at)::timestamptz AS last_at,
    (SELECT count(*) FROM events e JOIN members b ON b.id = e.author_id JOIN persons p ON p.id = b.person_id
     WHERE e.conversation_id = c.conversation_id AND e.id > COALESCE(u.read_event_id, 0) AND e.kind = 'message' AND p.kind <> 'user'
       AND (p.kind <> 'external' OR EXISTS (SELECT 1 FROM deliveries d WHERE d.event_id = e.id)))::integer AS unread,
    COALESCE((SELECT n.text <> '' FROM person_memories n WHERE n.agent_id = c.agent_id AND n.person_id = c.person_id ORDER BY n.version DESC LIMIT 1), false)::boolean AS noted,
    m.id AS member_id, m.problem,
    COALESCE((SELECT w.due_at FROM pending_wakes w WHERE w.member_id = m.id AND a.dormant_since IS NULL AND a.goodbye_at IS NULL), '0001-01-01 00:00:00+00')::timestamptz AS next_at
FROM private_chats c
JOIN conversations v ON v.id = c.conversation_id
JOIN agents a ON a.person_id = c.agent_id
JOIN members m ON m.conversation_id = c.conversation_id AND m.person_id = c.agent_id
JOIN persons you ON you.kind = 'user'
JOIN members u ON u.conversation_id = c.conversation_id AND u.person_id = you.id
LEFT JOIN LATERAL (
    SELECT e.id, e.occurred_at FROM events e WHERE e.conversation_id = c.conversation_id AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE (c.conversation_id = sqlc.narg(conversation_id)
   OR c.agent_id = sqlc.narg(agent_id) AND (c.access = 'allowed' OR c.access = '' AND a.private_open) = @open::boolean)
ORDER BY last.id DESC NULLS LAST, c.conversation_id
LIMIT @most;

-- name: CountPrivate :one
-- How many people ever wrote to an agent: those it may talk with, and the others.
SELECT count(*) FILTER (WHERE c.access = 'allowed' OR c.access = '' AND a.private_open) AS open,
    count(*) FILTER (WHERE NOT (c.access = 'allowed' OR c.access = '' AND a.private_open)) AS shut
FROM private_chats c JOIN agents a ON a.person_id = c.agent_id
WHERE c.agent_id = @agent_id;

-- name: FindPrivate :many
-- An agent's private chats by the beginning of their id, or by the name in full.
SELECT sqlc.embed(v), c.agent_id, c.person_id, m.id AS member_id, (c.access = 'allowed' OR c.access = '' AND a.private_open)::boolean AS open, c.access
FROM private_chats c
JOIN conversations v ON v.id = c.conversation_id
JOIN agents a ON a.person_id = c.agent_id
JOIN members m ON m.conversation_id = c.conversation_id AND m.person_id = c.agent_id
WHERE c.agent_id = @agent_id
  AND (length(@id::text) >= 8 AND left(v.id::text, length(@id::text)) = @id::text OR @name::text <> '' AND lower(v.topic) = lower(@name::text))
ORDER BY left(v.id::text, length(@id::text)) = @id::text DESC, c.last_heard_at DESC
LIMIT 10;

-- name: SetPrivateAccess :exec
UPDATE private_chats SET access = @access WHERE conversation_id = @conversation_id;

-- name: SetPrivateRules :exec
UPDATE agents SET private_open = @open, private_limit = @wakes WHERE agents.person_id = @agent_id;

-- name: ShutPrivate :exec
-- Nobody hands over any more what others said in those of an agent's private chats
-- that are shut, nor sends them what is still waiting.
WITH shut AS (
    SELECT c.conversation_id FROM private_chats c JOIN agents a ON a.person_id = c.agent_id
    WHERE c.agent_id = @agent_id AND NOT (c.access = 'allowed' OR c.access = '' AND a.private_open)
), unheard AS (
    UPDATE deliveries d SET state = 'unheard'
    FROM events e, members m, persons p
    WHERE e.id = d.event_id AND d.state = 'pending' AND e.conversation_id IN (SELECT conversation_id FROM shut)
      AND m.id = e.author_id AND p.id = m.person_id AND p.kind = 'external'
)
UPDATE im_outgoing o SET state = 'failed', reason = @reason
FROM events e WHERE e.id = o.event_id AND o.state = 'waiting' AND e.conversation_id IN (SELECT conversation_id FROM shut);

-- name: IsShutFor :one
-- Whether somebody whom an agent said something may not talk with it any more, or, where
-- that was a group, whether the agent may not speak there any more.
SELECT COALESCE(
    (SELECT NOT (c.access = 'allowed' OR c.access = '' AND a.private_open) FROM private_chats c JOIN agents a ON a.person_id = c.agent_id WHERE c.conversation_id = e.conversation_id),
    outside(e.conversation_id) = 'group' AND m.left_at IS NOT NULL, false)::boolean AS shut
FROM events e LEFT JOIN members m ON m.id = e.author_id
WHERE e.id = @event_id;

-- name: HurryOutside :exec
-- The user changed how often an agent may be woken, or by whom: wherever people from outside
-- are, or are behind what it is told of, it looks again at once, and rests until it is time.
UPDATE pending_wakes w SET due_at = @now
FROM members m
WHERE m.id = w.member_id AND m.person_id = @agent_id::uuid AND m.problem IS NULL AND w.due_at > @now
  AND (outside(m.conversation_id) <> '' OR EXISTS (
    SELECT FROM deliveries d WHERE d.member_id = m.id AND d.state = 'pending' AND d.wakes AND counted_for(d.event_id, m.id) IS NOT NULL));

-- name: TakePrivateWake :exec
INSERT INTO private_wakes (conversation_id, at) VALUES (@conversation_id, @at);

-- name: ForgetPrivateWakes :exec
DELETE FROM private_wakes WHERE conversation_id = @conversation_id AND at <= @before;

-- name: PrivateWakes :one
-- How many wakes there were after a time, how many may be, and when the one was
-- that has to be over before there can be another; that is the year 1 when there
-- can be one now.
SELECT a.private_limit AS most, (SELECT count(*) FROM private_wakes t WHERE t.conversation_id = c.conversation_id AND t.at > @after)::integer AS used,
    COALESCE((SELECT t.at FROM private_wakes t WHERE t.conversation_id = c.conversation_id AND t.at > @after
        ORDER BY t.at DESC OFFSET a.private_limit - 1 LIMIT 1), '0001-01-01 00:00:00+00')::timestamptz AS last_in
FROM private_chats c JOIN agents a ON a.person_id = c.agent_id
WHERE c.conversation_id = @conversation_id;

-- name: LatestPersonMemory :one
SELECT * FROM person_memories WHERE agent_id = @agent_id AND person_id = @person_id ORDER BY version DESC LIMIT 1;

-- name: InsertPersonMemory :exec
INSERT INTO person_memories (agent_id, person_id, version, text, step, created_at) VALUES (@agent_id, @person_id, @version, @text, @step, @now);

-- name: CurrentPersonMemories :many
-- What an agent keeps about each person, those it changed last first.
SELECT n.*, c.conversation_id, v.topic, c.platform_name, c.handle FROM (
    SELECT DISTINCT ON (l.person_id) l.* FROM person_memories l WHERE l.agent_id = @agent_id ORDER BY l.person_id, l.version DESC
) n
JOIN private_chats c ON c.agent_id = n.agent_id AND c.person_id = n.person_id
JOIN conversations v ON v.id = c.conversation_id
ORDER BY n.created_at DESC, n.person_id;

-- name: PersonMemoryVersions :many
-- The newest first.
SELECT * FROM person_memories WHERE agent_id = @agent_id AND person_id = @person_id ORDER BY version DESC;

-- name: WhoSaid :one
SELECT author_id::uuid FROM events WHERE id = @id;
