-- name: AskForSecret :one
INSERT INTO secret_requests (id, conversation_id, member_id, space_id, space_name, body, asked_at)
VALUES (@id, @conversation_id, @member_id, @space_id, @space_name, @body, @now)
RETURNING *;

-- name: SecretsByID :many
SELECT sqlc.embed(r), COALESCE(m.person_id, m.coding_agent_id)::uuid AS asker, (m.coding_agent_id IS NOT NULL)::boolean AS by_coding
FROM secret_requests r JOIN members m ON m.id = r.member_id
WHERE r.id = ANY(@ids::uuid[]);

-- name: OpenSecrets :many
-- Those that are not over, the first asked first.
SELECT sqlc.embed(r), COALESCE(m.person_id, m.coding_agent_id)::uuid AS asker, (m.coding_agent_id IS NOT NULL)::boolean AS by_coding
FROM secret_requests r JOIN members m ON m.id = r.member_id
WHERE r.state IN ('open', 'sending', 'running')
ORDER BY r.number;

-- name: OpenSecretsOf :many
-- Those that the user has yet to enter for an agent, wherever it asked.
SELECT r.* FROM secret_requests r JOIN members m ON m.id = r.member_id
WHERE m.person_id = @agent_id::uuid AND r.state IN ('open', 'sending', 'running')
ORDER BY r.number;

-- name: SendSecret :execrows
-- From here on whoever gets the row sends it, and nobody else.
UPDATE secret_requests SET state = 'sending', tries = tries + 1, problem = NULL WHERE id = @id AND state = 'open';

-- name: SecretRuns :execrows
UPDATE secret_requests SET state = 'running' WHERE id = @id AND state = 'sending' AND tries = @tries;

-- name: SecretWritten :exec
UPDATE secret_requests SET body = @body WHERE id = @id;

-- name: ReopenSecret :execrows
-- It came to nothing, and the user can enter it again.
UPDATE secret_requests SET state = 'open', problem = @problem WHERE id = @id AND state IN ('sending', 'running') AND tries = @tries;

-- name: IsSecretDeserted :one
-- Whether nobody is there any more to do something with it: the conversation is archived, or
-- whoever asked has left it or said goodbye.
SELECT (c.archived_at IS NOT NULL OR m.left_at IS NOT NULL OR a.goodbye_at IS NOT NULL)::boolean
FROM secret_requests r JOIN conversations c ON c.id = r.conversation_id JOIN members m ON m.id = r.member_id
LEFT JOIN agents a ON a.person_id = m.person_id
WHERE r.id = @id;

-- name: SettleSecret :one
UPDATE secret_requests SET state = @state, settled_at = @now::timestamptz
WHERE id = @id AND state = ANY(@was::text[])
RETURNING *;

-- name: WithdrawSecrets :many
-- What was asked in a conversation, by one member or all, and the user has not entered. What is
-- on its way comes to its end, and is taken back then when that was none (IsSecretDeserted).
UPDATE secret_requests SET state = 'withdrawn', settled_at = @now::timestamptz
WHERE conversation_id = @conversation_id AND (sqlc.narg(member_id)::uuid IS NULL OR member_id = sqlc.narg(member_id)) AND state = 'open'
RETURNING *;
