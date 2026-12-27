-- name: KeepFavorite :exec
INSERT INTO favorites (agent_id, first_entry, kept_at) VALUES (@agent_id, @first_entry, @now)
ON CONFLICT (agent_id, first_entry) DO NOTHING;

-- name: DropFavorite :exec
DELETE FROM favorites WHERE agent_id = @agent_id AND first_entry = @first_entry;

-- name: IsFavorite :one
SELECT EXISTS (SELECT 1 FROM favorites WHERE agent_id = @agent_id AND first_entry = @first_entry);

-- name: CountFavorites :one
SELECT count(*) FROM favorites WHERE agent_id = @agent_id;

-- name: FavoritesBefore :many
-- Those of an agent that began before one of its entries, the latest first.
SELECT first_entry FROM favorites WHERE agent_id = @agent_id AND first_entry < @before
ORDER BY first_entry DESC LIMIT @most;

-- name: FavoritesIn :many
-- Those of any agent in a conversation.
SELECT f.agent_id, f.first_entry
FROM favorites f JOIN timeline t ON t.agent_id = f.agent_id AND t.seq = f.first_entry
JOIN contexts c ON c.id = t.context_id JOIN members m ON m.id = c.member_id
WHERE m.conversation_id = @conversation_id
ORDER BY f.agent_id, f.first_entry;

-- name: SaidAt :one
-- Where a message of an agent's is on its own timeline. The one that it opened a room with
-- it did not say there: it heard that of itself when it first woke in the room.
SELECT t.agent_id, t.seq
FROM events e JOIN members m ON m.id = e.author_id JOIN timeline t ON t.agent_id = m.person_id AND t.event_id = e.id
WHERE e.id = @event_id AND e.conversation_id = @conversation_id::uuid AND e.kind = 'message';

-- name: VendorsOf :many
-- Which program each of some coding agents is.
SELECT id, vendor FROM coding_agents WHERE id = ANY(@ids::uuid[]);
