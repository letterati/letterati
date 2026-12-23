-- name: ListProviders :many
SELECT * FROM providers;

-- name: GetProvider :one
SELECT * FROM providers WHERE id = @id;

-- name: PutProvider :exec
INSERT INTO providers (id, credential, account, base_url, connected_at)
VALUES (@id, @credential, @account, @base_url, @connected_at)
ON CONFLICT (id) DO UPDATE SET credential = excluded.credential, account = excluded.account,
    base_url = excluded.base_url, connected_at = excluded.connected_at;

-- name: DeleteProvider :exec
DELETE FROM providers WHERE id = @id;

-- name: ListUsages :many
SELECT * FROM usages;

-- name: GetUsage :one
SELECT * FROM usages WHERE usage = @usage;

-- name: PutUsage :exec
INSERT INTO usages (usage, provider, model) VALUES (@usage, @provider, @model)
ON CONFLICT (usage) DO UPDATE SET provider = excluded.provider, model = excluded.model;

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
