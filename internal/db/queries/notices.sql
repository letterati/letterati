-- name: CloseNotice :exec
-- What happens from now on is another notice, once the one there is began long enough ago.
UPDATE notices SET counting = false WHERE subject = @subject AND counting AND first_at <= @before;

-- name: PutNotice :exec
-- The same thing again is counted, and shown as it was the last time. That something was
-- sent of it stays true when nothing is sent the next time.
INSERT INTO notices (id, kind, subject, first_at, last_at, agent_id, space_id, conversation_id, other_conversation_id, details, going_since, outgoing_id, platform_name)
VALUES (@id, @kind, @subject, @now, @now, sqlc.narg(agent_id), sqlc.narg(space_id), sqlc.narg(conversation_id), sqlc.narg(other_conversation_id), @details, sqlc.narg(going_since), sqlc.narg(outgoing_id), @platform_name)
ON CONFLICT (subject) WHERE counting DO UPDATE SET
    count = notices.count + 1, last_at = GREATEST(notices.last_at, excluded.last_at), details = excluded.details, going_since = excluded.going_since,
    outgoing_id = COALESCE(excluded.outgoing_id, notices.outgoing_id),
    platform_name = COALESCE(NULLIF(excluded.platform_name, ''), notices.platform_name);

-- name: ListNotices :many
-- The latest, with how it stands with what was sent of each.
SELECT sqlc.embed(n), COALESCE(o.state, '')::text AS sending, COALESCE(s.name, '')::text AS space_name,
    COALESCE(c.topic, '')::text AS topic, COALESCE(d.topic, '')::text AS other_topic,
    (a.main_conversation_id IS NOT DISTINCT FROM n.conversation_id)::boolean AS main,
    (a.main_conversation_id IS NOT DISTINCT FROM n.other_conversation_id)::boolean AS other_main,
    EXISTS (SELECT 1 FROM private_chats p WHERE p.conversation_id = n.conversation_id) AS private,
    EXISTS (SELECT 1 FROM private_chats p WHERE p.conversation_id = n.other_conversation_id) AS other_private
FROM notices n
LEFT JOIN im_outgoing o ON o.id = n.outgoing_id
LEFT JOIN spaces s ON s.id = n.space_id
LEFT JOIN agents a ON a.person_id = n.agent_id
LEFT JOIN conversations c ON c.id = n.conversation_id
LEFT JOIN conversations d ON d.id = n.other_conversation_id
ORDER BY n.last_at DESC, n.id
LIMIT @most;

-- name: NoticesStanding :one
-- revision is another number after every notice.
SELECT COALESCE(sum(count), 0)::bigint AS revision, COALESCE(bool_or(NOT seen), false)::boolean AS unseen FROM notices;

-- name: SeeNotices :execrows
-- Those the page showed, and all from before them, of which it shows no more.
UPDATE notices SET seen = true
WHERE NOT seen AND (id = ANY(@ids::uuid[]) OR last_at < (SELECT min(last_at) FROM notices WHERE id = ANY(@ids::uuid[])));

-- name: FailedFor :one
-- Whose wake it was that failed, and whether it was for nothing but a nap.
SELECT m.person_id::uuid AS agent_id, COALESCE((
    SELECT bool_and(e.kind = 'nap') FROM deliveries d JOIN events e ON e.id = d.event_id
    WHERE d.member_id = m.id AND d.state <> 'handled' AND d.wakes
), false)::boolean AS only_nap
FROM members m WHERE m.id = @member_id;

-- name: GoingSince :one
-- Since when something of a subject goes on that was noted after a time.
SELECT going_since FROM notices WHERE subject = @subject AND last_at >= @after AND going_since IS NOT NULL ORDER BY last_at DESC LIMIT 1;
