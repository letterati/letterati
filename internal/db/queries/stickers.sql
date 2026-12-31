-- name: InsertSticker :exec
INSERT INTO stickers (id, agent_id, kind, name, note, favorite, file_id, sha256, format, emoji, platform, unique_id, emoji_id, set_name, created_at)
VALUES (@id, @agent_id, @kind, @name, @note, @favorite, @file_id, @sha256, @format, @emoji, @platform, @unique_id, @emoji_id, @set_name, @now);

-- name: StickersOf :many
-- What an agent has, the oldest first.
SELECT sqlc.embed(s), sqlc.embed(f) FROM stickers s JOIN files f ON f.id = s.file_id
WHERE s.agent_id = @agent_id AND s.deleted_at IS NULL ORDER BY s.created_at, s.id;

-- name: StickersEver :many
-- What it has and what it deleted, the newest first.
SELECT sqlc.embed(s), sqlc.embed(f) FROM stickers s JOIN files f ON f.id = s.file_id
WHERE s.agent_id = @agent_id ORDER BY s.created_at DESC, s.id;

-- name: StickerNamed :one
SELECT sqlc.embed(s), sqlc.embed(f) FROM stickers s JOIN files f ON f.id = s.file_id
WHERE s.agent_id = @agent_id AND s.name = @name AND s.deleted_at IS NULL;

-- name: SameSticker :one
-- The one an agent has that is the same as one with a file: by what the platform calls it,
-- or else by what is in the file.
SELECT sqlc.embed(s), sqlc.embed(f) FROM stickers s JOIN files f ON f.id = s.file_id
WHERE s.agent_id = @agent_id AND s.deleted_at IS NULL AND (
    s.platform = @platform::text AND (@emoji_id::text <> '' AND s.emoji_id = @emoji_id OR @emoji_id = '' AND s.emoji_id = '' AND @unique_id::text <> '' AND s.unique_id = @unique_id)
    OR (s.kind = 'custom_emoji') = (@emoji_id <> '') AND s.sha256 = (SELECT o.sha256 FROM files o WHERE o.id = @file_id::uuid))
ORDER BY s.sha256 = (SELECT o.sha256 FROM files o WHERE o.id = @file_id), s.created_at LIMIT 1;

-- name: RenameSticker :one
UPDATE stickers SET name = @to_name WHERE agent_id = @agent_id AND name = @name AND deleted_at IS NULL RETURNING *;

-- name: NoteSticker :one
UPDATE stickers SET note = @note WHERE agent_id = @agent_id AND name = @name AND deleted_at IS NULL RETURNING *;

-- name: FavorSticker :one
-- No row comes back when it is so already.
UPDATE stickers SET favorite = @favorite WHERE agent_id = @agent_id AND name = @name AND deleted_at IS NULL AND favorite <> @favorite RETURNING *;

-- name: DeleteSticker :one
UPDATE stickers SET deleted_at = @now::timestamptz WHERE agent_id = @agent_id AND name = @name AND deleted_at IS NULL RETURNING *;

-- name: InsertStickerChange :exec
INSERT INTO sticker_changes (sticker_id, change, name, note, favorite, agent_id, step, created_at)
VALUES (@sticker_id, @change, @name, @note, @favorite, @agent_id, sqlc.narg(step), @now);

-- name: StickerChanges :many
-- The newest first.
SELECT * FROM sticker_changes WHERE sticker_id = @sticker_id ORDER BY id DESC;

-- name: StickersSent :many
-- How often an agent has sent each that it has or had, and where it last did, as a message
-- of its own or within words.
SELECT i.item::uuid AS item, count(*) AS times, max(e.id)::bigint AS last_event,
    (array_agg(e.conversation_id ORDER BY e.id DESC))[1]::uuid AS last_conversation, (array_agg(e.occurred_at ORDER BY e.id DESC))[1]::timestamptz AS last_at
FROM members m JOIN events e ON e.author_id = m.id
CROSS JOIN LATERAL (
    SELECT DISTINCT f->'sticker'->>'item' AS item
    FROM jsonb_array_elements(COALESCE(e.payload->'files', '[]') || COALESCE(e.payload->'emoji', '[]')) f WHERE f->'sticker' ? 'item'
) i
WHERE m.person_id = @agent_id::uuid AND e.kind = 'message' AND (e.payload ? 'emoji' OR e.payload->'files'->0 ? 'sticker')
GROUP BY i.item;

-- name: EmojiIn :many
-- The custom emoji that the agents have who are in a conversation, the favorites first, and
-- of each agent the latest first. Several may have the same.
SELECT sqlc.embed(s), sqlc.embed(f) FROM members m JOIN stickers s ON s.agent_id = m.person_id JOIN files f ON f.id = s.file_id
WHERE m.conversation_id = @conversation_id AND m.left_at IS NULL AND s.kind = 'custom_emoji' AND s.deleted_at IS NULL
ORDER BY s.favorite DESC, m.joined_at, s.agent_id, s.created_at DESC, s.id;

-- name: IsSticker :one
-- Whether a file is one of a sticker or a custom emoji: in a library, in a message, or
-- within words.
SELECT (EXISTS (SELECT FROM stickers s WHERE s.file_id = f.id) OR EXISTS (SELECT FROM custom_emoji c WHERE c.file_id = f.id)
    OR EXISTS (SELECT FROM events e, jsonb_array_elements(e.payload->'files') x WHERE e.id = f.event_id AND e.kind = 'message' AND x->>'id' = f.id::text AND x ? 'sticker'))::boolean
FROM files f WHERE f.id = @id;

-- name: StickerSent :one
-- A sticker by the number of its file, as the latest message has it that the agent may find:
-- in one conversation, or in any that the agent is in now. It is the only file of a message.
SELECT (e.payload->'files'->0)::jsonb AS file FROM events e
WHERE e.kind = 'message' AND e.payload->'files'->0 ? 'sticker' AND (e.payload->'files'->0->>'number')::bigint = @number::bigint
    AND EXISTS (SELECT FROM members m WHERE m.conversation_id = e.conversation_id AND m.person_id = @agent_id::uuid AND m.left_at IS NULL)
    AND (sqlc.narg(conversation_id)::uuid IS NULL OR e.conversation_id = sqlc.narg(conversation_id))
    AND may_find(e.conversation_id, e.author_id, e.payload, @agent_id::uuid)
ORDER BY e.id DESC LIMIT 1;

-- name: MessageFor :one
-- What was said in one of the messages of a conversation, when the agent may find it.
SELECT payload FROM events WHERE id = @id AND conversation_id = @conversation_id::uuid AND kind = 'message'
    AND may_find(conversation_id, author_id, payload, @agent_id::uuid);

-- name: MessageWithEmoji :one
-- The latest message or reaction of a conversation that has a custom emoji and that the agent
-- may find: by its id in the text or the reaction, or, where an agent said it, among the
-- pictures of that. The pictures are those of either.
SELECT COALESCE(payload #>> '{via,platform}', '')::text AS platform, COALESCE(CASE kind WHEN 'reaction' THEN payload->'pictures' ELSE payload->'emoji' END, '[]')::jsonb AS pictures
FROM events WHERE conversation_id = @conversation_id::uuid
    AND (kind IN ('message', 'edited') AND (strpos(payload->>'text', '<emoji id="' || @emoji_id::text || '">') > 0
            OR payload->'emoji' @> jsonb_build_array(jsonb_build_object('sticker', jsonb_build_object('emoji_id', @emoji_id))))
        OR kind = 'reaction' AND EXISTS (SELECT FROM jsonb_array_elements_text(payload->'emoji') one WHERE strpos(one, '<emoji id="' || @emoji_id || '">') = 1))
    AND may_find(conversation_id, author_id, payload, @agent_id::uuid)
ORDER BY id DESC LIMIT 1;
