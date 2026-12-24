-- name: ListProviders :many
-- In the order they were first connected, which changing one does not change.
SELECT * FROM providers ORDER BY connected_at, id;

-- name: GetProvider :one
SELECT * FROM providers WHERE id = @id;

-- name: PutProvider :exec
INSERT INTO providers (id, credential, account, base_url, connected_at, name, context_length)
VALUES (@id, @credential, @account, @base_url, @connected_at, @name, @context_length)
ON CONFLICT (id) DO UPDATE SET credential = excluded.credential, account = excluded.account,
    base_url = excluded.base_url, name = excluded.name, context_length = excluded.context_length;

-- name: DeleteProvider :exec
DELETE FROM providers WHERE id = @id;

-- name: ListUsages :many
SELECT * FROM usages;

-- name: GetTarget :one
-- What an agent has of its own comes before the default.
SELECT provider, model, p.context_length FROM (
    SELECT 1 AS place, o.provider, o.model FROM agent_usages o WHERE o.agent_id = @agent_id AND o.usage = @usage
    UNION ALL
    SELECT 2, d.provider, d.model FROM usages d WHERE d.usage = @usage
) AS either JOIN providers p ON p.id = provider ORDER BY place LIMIT 1;

-- name: PutOwnUsage :exec
INSERT INTO agent_usages (agent_id, usage, provider, model) VALUES (@agent_id, @usage, @provider, @model)
ON CONFLICT (agent_id, usage) DO UPDATE SET provider = excluded.provider, model = excluded.model;

-- name: DeleteOwnUsage :exec
DELETE FROM agent_usages WHERE agent_id = @agent_id AND usage = @usage;

-- name: PutUsage :exec
INSERT INTO usages (usage, provider, model) VALUES (@usage, @provider, @model)
ON CONFLICT (usage) DO UPDATE SET provider = excluded.provider, model = excluded.model;

-- name: DeleteUsage :exec
DELETE FROM usages WHERE usage = @usage;

-- name: PutUsageIfNone :exec
INSERT INTO usages (usage, provider, model) VALUES (@usage, @provider, @model)
ON CONFLICT (usage) DO NOTHING;

-- name: LockProvider :one
SELECT * FROM providers WHERE id = @id FOR UPDATE;

-- name: SetCredential :exec
UPDATE providers SET credential = @credential WHERE id = @id;

-- name: GetChatGPTClient :one
SELECT client_id FROM chatgpt_client;

-- name: PutChatGPTClient :exec
INSERT INTO chatgpt_client (client_id) VALUES (@client_id)
ON CONFLICT (singleton) DO UPDATE SET client_id = excluded.client_id;
