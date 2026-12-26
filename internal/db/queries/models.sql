-- name: ListProviders :many
-- In the order they were first connected, which changing one does not change.
SELECT * FROM providers ORDER BY connected_at, id;

-- name: GetProvider :one
SELECT * FROM providers WHERE id = @id;

-- name: PutProvider :exec
INSERT INTO providers (id, credential, account, base_url, connected_at, name)
VALUES (@id, @credential, @account, @base_url, @connected_at, @name)
ON CONFLICT (id) DO UPDATE SET credential = excluded.credential, account = excluded.account,
    base_url = excluded.base_url, name = excluded.name;

-- name: DeleteProvider :exec
DELETE FROM providers WHERE id = @id;

-- name: ListModels :many
-- Every list, the default ones first. A row without a model says that there is a list.
SELECT * FROM model_lists ORDER BY agent_id NULLS FIRST, usage, place;

-- name: ModelsOf :many
-- An agent's own list for a use, or the default when it has none.
SELECT l.provider, l.model, l.effort, (p.id IS NOT NULL)::boolean AS connected, COALESCE(n.listed_context_length, 0)::integer AS listed_context_length, COALESCE(n.custom_context_length, 0)::integer AS custom_context_length
FROM model_lists l LEFT JOIN providers p ON p.id = l.provider LEFT JOIN provider_models n ON n.provider = l.provider AND n.model = l.model
WHERE l.usage = @usage AND l.agent_id IS NOT DISTINCT FROM (SELECT o.agent_id FROM model_lists o WHERE o.agent_id = @agent_id AND o.usage = @usage LIMIT 1)
ORDER BY l.place;

-- name: ClearModels :exec
DELETE FROM model_lists WHERE agent_id IS NOT DISTINCT FROM sqlc.narg(agent_id)::uuid AND usage = @usage;

-- name: AddModel :exec
INSERT INTO model_lists (agent_id, usage, place, provider, model, effort) VALUES (sqlc.narg(agent_id), @usage, @place, sqlc.narg(provider), sqlc.narg(model), @effort);

-- name: AddModelIfNone :exec
-- Puts one at the end of a default list of which none is connected, if there is room.
INSERT INTO model_lists (usage, place, provider, model)
SELECT @usage::text, COALESCE(max(l.place), 0) + 1, @provider::text, @model::text
FROM model_lists l LEFT JOIN providers p ON p.id = l.provider
WHERE l.agent_id IS NULL AND l.usage = @usage
HAVING count(p.id) = 0 AND count(*) < @most::integer;

-- name: DeleteModelsOfProvider :exec
DELETE FROM model_lists WHERE provider = @provider::text;

-- name: ListProviderModels :many
SELECT * FROM provider_models ORDER BY provider, model;

-- name: GetProviderModel :one
SELECT * FROM provider_models WHERE provider = @provider AND model = @model;

-- name: PutListedContextLength :exec
INSERT INTO provider_models (provider, model, listed_context_length) VALUES (@provider, @model, @listed_context_length)
ON CONFLICT (provider, model) DO UPDATE SET listed_context_length = excluded.listed_context_length;

-- name: PutCustomContextLength :exec
INSERT INTO provider_models (provider, model, custom_context_length) VALUES (@provider, @model, @custom_context_length)
ON CONFLICT (provider, model) DO UPDATE SET custom_context_length = excluded.custom_context_length;

-- name: LockProvider :one
SELECT * FROM providers WHERE id = @id FOR UPDATE;

-- name: SetCredential :exec
UPDATE providers SET credential = @credential WHERE id = @id;

-- name: GetChatGPTClient :one
SELECT client_id FROM chatgpt_client;

-- name: PutChatGPTClient :exec
INSERT INTO chatgpt_client (client_id) VALUES (@client_id)
ON CONFLICT (singleton) DO UPDATE SET client_id = excluded.client_id;
