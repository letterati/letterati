-- name: LockInstallation :exec
-- Agents are made and events recorded one after another. An event then gets
-- its id in the order they become visible, and whoever reads on from one
-- misses none.
SELECT 1 FROM installation FOR UPDATE;

-- name: PutUser :one
-- The user is made with the first agent, or when they say something of themselves. What
-- they sign a letter with is their name as well while they have none, or while it is only
-- from the letter that is written again.
INSERT INTO persons (id, kind, name, created_at) VALUES (@id, 'user', @name, @now)
ON CONFLICT (kind) WHERE kind = 'user'
DO UPDATE SET name = CASE WHEN persons.name IN ('', @before::text) THEN excluded.name ELSE persons.name END
RETURNING id;

-- name: GetProfile :one
-- What the user says of themselves. There is no row before there is anybody.
SELECT name, COALESCE(home_time_zone, '')::text AS home_time_zone, bio FROM persons WHERE kind = 'user';

-- name: PutProfile :exec
UPDATE persons SET name = @name, home_time_zone = NULLIF(@home_time_zone::text, ''), bio = @bio WHERE kind = 'user';

-- name: PutPerson :exec
INSERT INTO persons (id, kind, name, created_at) VALUES (@id, 'agent', @name, @now)
ON CONFLICT (id) DO UPDATE SET name = excluded.name;

-- name: CreateConversation :exec
INSERT INTO conversations (id, created_at) VALUES (@id, @now);

-- name: CreateMember :exec
INSERT INTO members (id, conversation_id, person_id, joined_at) VALUES (@id, @conversation_id, @person_id::uuid, @now);

-- name: MembersOf :many
-- Everybody who is or was in some conversations, in the order they came; those
-- who came together have the coding agent last. who is the person's id or the
-- coding agent's, and awake says that they can hear something: a coding agent
-- cannot once its Space is deleted, nor an agent once the user has said goodbye to
-- it. What one that is only dormant is told waits. called is the name of somebody from outside
-- and handle what else they go by, which they have only here: in a private chat it is what that is called.
SELECT m.conversation_id, m.id, COALESCE(m.person_id, m.coding_agent_id)::uuid AS who, (m.left_at IS NULL)::boolean AS present,
    COALESCE(p.kind, 'coding')::text AS kind, (a.awake_at IS NOT NULL AND a.goodbye_at IS NULL OR c.space_id IS NOT NULL)::boolean AS awake,
    (a.dormant_since IS NOT NULL)::boolean AS dormant,
    COALESCE(c.vendor, '')::text AS vendor, m.problem,
    CASE WHEN p.kind = 'external' THEN COALESCE(NULLIF(m.called, ''), (SELECT v.topic FROM conversations v WHERE v.id = m.conversation_id)) ELSE '' END::text AS called, m.handle
FROM members m
LEFT JOIN persons p ON p.id = m.person_id
LEFT JOIN agents a ON a.person_id = m.person_id
LEFT JOIN coding_agents c ON c.id = m.coding_agent_id
WHERE m.conversation_id = ANY(@ids::uuid[])
ORDER BY m.joined_at, p.created_at, p.id;

-- name: PutAgent :exec
INSERT INTO agents (person_id, main_conversation_id, about, user_name, language)
VALUES (@person_id, @main_conversation_id, @about, @user_name, @language)
ON CONFLICT (person_id) DO UPDATE
SET about = excluded.about, user_name = excluded.user_name, language = excluded.language;

-- name: PutFirstVersion :exec
-- What the first letter brought. One nobody has read may be written again.
INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, created_at)
VALUES (@agent_id, 1, @name, @about, @user_name, false, @now)
ON CONFLICT (agent_id, version) DO UPDATE
SET name = excluded.name, about = excluded.about, user_name = excluded.user_name, created_at = excluded.created_at;

-- name: PutVersion :exec
INSERT INTO agent_versions (agent_id, version, name, about, user_name, by_self, restored_version, created_at)
VALUES (@agent_id, @version, @name, @about, @user_name, @by_self, NULLIF(@restored_version::integer, 0), @now);

-- name: AgentVersions :many
-- The newest first.
SELECT * FROM agent_versions WHERE agent_id = @agent_id ORDER BY version DESC;

-- name: AgentVersion :one
SELECT * FROM agent_versions WHERE agent_id = @agent_id AND version = @version;

-- name: ListAgents :many
-- With how much of what was said in its main conversation the user has not read.
SELECT sqlc.embed(p), sqlc.embed(a), m.id AS member_id, m.problem,
    you.name AS user_full_name, COALESCE(you.home_time_zone, '')::text AS home_time_zone, you.bio AS user_bio,
    (SELECT max(v.version) FROM agent_versions v WHERE v.agent_id = a.person_id)::integer AS version,
    v.file_id AS avatar_file_id,
    (SELECT count(*) FROM events e
     WHERE e.conversation_id = u.conversation_id AND e.id > COALESCE(u.read_event_id, 0)
       AND e.kind = 'message' AND e.author_id IS DISTINCT FROM u.id)::integer AS unread
FROM agents a
JOIN persons p ON p.id = a.person_id
JOIN members m ON m.conversation_id = a.main_conversation_id AND m.person_id = a.person_id
JOIN persons you ON you.kind = 'user'
JOIN members u ON u.conversation_id = a.main_conversation_id AND u.person_id = you.id
LEFT JOIN avatars v ON v.person_id = a.person_id AND v.version = (SELECT max(l.version) FROM avatars l WHERE l.person_id = a.person_id)
ORDER BY p.created_at, p.id;

-- name: GetAgentOfMember :one
SELECT sqlc.embed(p), sqlc.embed(a), m.conversation_id, m.problem,
    COALESCE((SELECT you.name FROM persons you WHERE you.kind = 'user'), '')::text AS user_full_name,
    COALESCE((SELECT you.home_time_zone FROM persons you WHERE you.kind = 'user'), '')::text AS home_time_zone,
    COALESCE((SELECT you.bio FROM persons you WHERE you.kind = 'user'), '')::text AS user_bio,
    outside(m.conversation_id)::text AS outside,
    (SELECT max(v.version) FROM agent_versions v WHERE v.agent_id = a.person_id)::integer AS version
FROM members m
JOIN agents a ON a.person_id = m.person_id
JOIN persons p ON p.id = m.person_id
WHERE m.id = @member_id;

-- name: GetAgent :one
SELECT * FROM agents WHERE person_id = @person_id;

-- name: LockAgent :exec
-- Its timeline has one writer at a time.
SELECT 1 FROM agents WHERE person_id = @person_id FOR NO KEY UPDATE;

-- name: SetLanguage :execrows
UPDATE agents SET language = @language WHERE person_id = @person_id;

-- name: SetSeesAgentlessRooms :execrows
UPDATE agents SET sees_agentless_rooms = @sees WHERE person_id = @person_id;

-- name: SetHandle :exec
UPDATE agents SET handle = @handle WHERE person_id = @person_id;

-- name: SetHue :exec
UPDATE agents SET hue = @hue WHERE person_id = @person_id;

-- name: SetAwake :execrows
-- A model answered for the first time.
UPDATE agents SET awake_at = @now WHERE person_id = @person_id AND awake_at IS NULL;

-- name: SetDormant :exec
UPDATE agents SET dormant_since = sqlc.narg(since) WHERE person_id = @person_id;

-- name: SetGoodbye :exec
UPDATE agents SET goodbye_at = sqlc.narg(at) WHERE person_id = @person_id;

-- name: ListGoodbyes :many
-- Those that are saying goodbye, the first one first.
SELECT person_id, goodbye_at::timestamptz AS at FROM agents WHERE goodbye_at IS NOT NULL AND dormant_since IS NULL ORDER BY goodbye_at;

-- name: GoodbyeWords :one
-- What the user said with the goodbye that an agent has not looked at. There is no
-- row when it has, and no words when there were none.
SELECT COALESCE((SELECT w.payload->>'text' FROM events w WHERE w.id = (e.payload->>'words')::bigint), '')::text
FROM events e JOIN deliveries d ON d.event_id = e.id
WHERE d.member_id = @member_id AND d.state = 'pending' AND e.kind = 'goodbye'
ORDER BY e.id DESC LIMIT 1;

-- name: SetProblem :exec
UPDATE members SET problem = @problem WHERE id = @member_id;

-- name: IsReplacedNews :one
-- Whether a member has something else there.
SELECT (replaced IS DISTINCT FROM @replaced::jsonb)::boolean FROM members WHERE id = @member_id;

-- name: SetReplaced :exec
-- Changes nothing for a member that has it already.
UPDATE members SET replaced = sqlc.narg(replaced) WHERE id = @member_id AND replaced IS DISTINCT FROM sqlc.narg(replaced)::jsonb;

-- name: IsReplacedToo :one
-- Whether another member there has the same.
SELECT EXISTS (SELECT 1 FROM members o WHERE o.conversation_id = @conversation_id AND o.id <> @member_id AND o.left_at IS NULL AND o.replaced = @replaced::jsonb);

-- name: ClearProblem :execrows
UPDATE members SET problem = NULL WHERE id = @member_id AND problem IS NOT NULL;

-- name: ClearProblemsOfAgent :exec
UPDATE members SET problem = NULL WHERE person_id = @person_id::uuid AND problem IS NOT NULL;

-- name: ForgetItems :exec
-- These take back a first wake that no model answered.
DELETE FROM context_items WHERE agent_id = @agent_id;

-- name: ForgetTimeline :exec
DELETE FROM timeline WHERE agent_id = @agent_id;

-- name: ForgetContexts :exec
DELETE FROM contexts WHERE member_id = @member_id;

-- name: ForgetSeen :exec
UPDATE deliveries SET state = 'pending' WHERE member_id = @member_id;

-- name: DeleteAgent :exec
-- The agent with its main conversation and all that was said there, once the
-- three above have run. The user stays.
WITH gone AS (DELETE FROM agents WHERE agents.person_id = @id RETURNING main_conversation_id),
     away AS (DELETE FROM conversations c USING gone WHERE c.id = gone.main_conversation_id RETURNING c.id),
     left_there AS (DELETE FROM members m USING away WHERE m.conversation_id = away.id RETURNING m.id),
     said AS (DELETE FROM events e USING away WHERE e.conversation_id = away.id),
     due AS (DELETE FROM pending_wakes w USING left_there l WHERE w.member_id = l.id),
     sent AS (DELETE FROM deliveries d USING left_there l WHERE d.member_id = l.id)
DELETE FROM persons p USING gone WHERE p.id = @id;

-- name: MarkRead :execrows
-- The user has read up to an event of the conversation. It only goes forward.
UPDATE members m SET read_event_id = e.id
FROM events e, persons p
WHERE e.id = @event_id AND e.conversation_id = @conversation_id
  AND m.conversation_id = e.conversation_id AND m.left_at IS NULL AND COALESCE(m.read_event_id, 0) < e.id
  AND p.id = m.person_id AND p.kind = 'user';
