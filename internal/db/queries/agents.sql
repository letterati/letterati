-- name: LockInstallation :exec
-- Agents are made and events recorded one after another. An event then gets
-- its id in the order they become visible, and whoever reads on from one
-- misses none.
SELECT 1 FROM installation FOR UPDATE;

-- name: PutUser :one
-- The user is made with the first agent. An empty name changes nothing.
INSERT INTO persons (id, kind, name, created_at) VALUES (@id, 'user', @name, @now)
ON CONFLICT (kind) WHERE kind = 'user'
DO UPDATE SET name = CASE WHEN excluded.name = '' THEN persons.name ELSE excluded.name END
RETURNING id;

-- name: PutPerson :exec
INSERT INTO persons (id, kind, name, created_at) VALUES (@id, 'agent', @name, @now)
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

-- name: CreateConversation :exec
INSERT INTO conversations (id, created_at) VALUES (@id, @now);

-- name: CreateMember :exec
INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES (@id, @conversation_id, @person_id, @now);

-- name: MembersOf :many
SELECT m.id, p.kind, a.awake_at IS NOT NULL AS awake
FROM members m
JOIN persons p ON p.id = m.person_id
LEFT JOIN agents a ON a.person_id = m.person_id
WHERE m.conversation_id = @conversation_id AND m.left_at IS NULL;

-- name: PutAgent :exec
INSERT INTO agents (person_id, main_conversation_id, about, user_name, language)
VALUES (@person_id, @main_conversation_id, @about, @user_name, @language)
ON CONFLICT (person_id) DO UPDATE
SET about = excluded.about, user_name = excluded.user_name, language = excluded.language, problem = NULL;

-- name: ListAgents :many
SELECT sqlc.embed(p), sqlc.embed(a), m.id AS member_id
FROM agents a
JOIN persons p ON p.id = a.person_id
JOIN members m ON m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id
ORDER BY p.created_at, p.id;

-- name: GetAgentOfMember :one
SELECT sqlc.embed(p), sqlc.embed(a), m.conversation_id
FROM members m
JOIN agents a ON a.person_id = m.person_id
JOIN persons p ON p.id = m.person_id
WHERE m.id = @member_id;

-- name: LockAgent :exec
-- Its timeline has one writer at a time.
SELECT 1 FROM agents WHERE person_id = @person_id FOR NO KEY UPDATE;

-- name: SetLanguage :execrows
UPDATE agents SET language = @language WHERE language <> @language;

-- name: SetHue :exec
UPDATE agents SET hue = @hue WHERE person_id = @person_id;

-- name: SetAnswered :execrows
-- A model answered: the agent is awake, and nothing is in its way.
UPDATE agents SET awake_at = COALESCE(awake_at, @now), problem = NULL
WHERE person_id = @person_id AND (awake_at IS NULL OR problem IS NOT NULL);

-- name: SetProblem :exec
UPDATE agents SET problem = @problem WHERE person_id = @person_id;

-- name: ForgetItems :exec
-- These four take back a first wake that no model answered.
DELETE FROM context_items WHERE agent_id = @agent_id;

-- name: ForgetTimeline :exec
DELETE FROM timeline WHERE agent_id = @agent_id;

-- name: ForgetContexts :exec
DELETE FROM contexts WHERE member_id = @member_id;

-- name: ForgetSeen :exec
UPDATE deliveries SET state = 'pending' WHERE member_id = @member_id;
