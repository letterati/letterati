-- name: SpokenToUser :many
-- The conversations where agents and coding agents said something to the user
-- between two events, in order. What names others alone is not for the user:
-- agents may go on like that among themselves for long. Nor is what is said in a
-- private chat, which makes no sound.
SELECT e.conversation_id::uuid AS conversation_id
FROM events e JOIN members m ON m.id = e.author_id LEFT JOIN persons p ON p.id = m.person_id
WHERE e.id > @after AND e.id <= @upto AND e.kind = 'message' AND p.kind IS DISTINCT FROM 'user'
  AND NOT EXISTS (SELECT 1 FROM private_chats c WHERE c.conversation_id = e.conversation_id)
  AND (e.payload->'to' IS NULL OR EXISTS (
    SELECT FROM members u JOIN persons o ON o.id = u.person_id AND o.kind = 'user'
    WHERE u.conversation_id = e.conversation_id AND e.payload->'to' ? u.id::text))
GROUP BY e.conversation_id ORDER BY min(e.id);

-- name: AskedOfUser :many
-- What coding agents wait for the user to approve, and in which rooms.
SELECT r.id, m.conversation_id FROM coding_requests r JOIN members m ON m.coding_agent_id = r.coding_agent_id
WHERE r.state = 'waiting' ORDER BY r.asked_at, r.id;
