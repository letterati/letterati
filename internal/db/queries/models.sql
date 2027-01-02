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
SELECT l.provider, l.model, l.effort, (p.id IS NOT NULL)::boolean AS connected
FROM model_lists l LEFT JOIN providers p ON p.id = l.provider
WHERE l.usage = @usage AND l.agent_id IS NOT DISTINCT FROM (SELECT o.agent_id FROM model_lists o WHERE o.agent_id = @agent_id AND o.usage = @usage LIMIT 1)
ORDER BY l.place;

-- name: ClearModels :exec
DELETE FROM model_lists WHERE agent_id IS NOT DISTINCT FROM sqlc.narg(agent_id)::uuid AND usage = @usage;

-- name: AddModel :exec
INSERT INTO model_lists (agent_id, usage, place, provider, model, effort) VALUES (sqlc.narg(agent_id), @usage, @place, sqlc.narg(provider), sqlc.narg(model), @effort);

-- name: AddModelIfNone :exec
-- Puts one at the end of a default list of which none is connected.
INSERT INTO model_lists (usage, place, provider, model)
SELECT @usage::text, COALESCE(max(l.place), 0) + 1, @provider::text, @model::text
FROM model_lists l LEFT JOIN providers p ON p.id = l.provider
WHERE l.agent_id IS NULL AND l.usage = @usage
HAVING count(p.id) = 0;

-- name: ListArrangements :many
SELECT * FROM model_arrangements;

-- name: GetArrangement :one
SELECT * FROM model_arrangements WHERE agent_id = @agent_id;

-- name: PutArrangement :exec
-- The agent does not know of it before it is told (KnowsModels).
INSERT INTO model_arrangements (agent_id, by_agent, at, models, ordered, known)
VALUES (@agent_id, @by_agent, @at, @models, @ordered, '')
ON CONFLICT (agent_id) DO UPDATE SET by_agent = excluded.by_agent, at = excluded.at, models = excluded.models, ordered = excluded.ordered;

-- name: KnowsModels :exec
UPDATE model_arrangements SET known = @known WHERE agent_id = @agent_id;

-- name: ForgetArrangement :exec
-- An agent whose models stand as in its list again, and that knows it, need not hear of what
-- becomes of the list.
DELETE FROM model_arrangements WHERE agent_id = @agent_id AND models = '[]';

-- name: DeleteModelsOfProvider :exec
DELETE FROM model_lists WHERE provider = @provider::text;

-- name: IsModelConfirmed :one
SELECT EXISTS (SELECT 1 FROM confirmed_models WHERE provider = @provider AND model = @model);

-- name: ConfirmModel :exec
INSERT INTO confirmed_models (provider, model) VALUES (@provider, @model) ON CONFLICT DO NOTHING;

-- name: LockProvider :one
SELECT * FROM providers WHERE id = @id FOR UPDATE;

-- name: SetCredential :exec
UPDATE providers SET credential = @credential WHERE id = @id;

-- name: GetChatGPTClient :one
SELECT client_id FROM chatgpt_client;

-- name: PutChatGPTClient :exec
INSERT INTO chatgpt_client (client_id) VALUES (@client_id)
ON CONFLICT (singleton) DO UPDATE SET client_id = excluded.client_id;
