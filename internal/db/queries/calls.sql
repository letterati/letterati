-- name: BeginCall :one
INSERT INTO model_calls (agent_id, purpose, provider, model, began_at) VALUES (@agent_id, @purpose, @provider, @model, @now)
RETURNING id;

-- name: EndCall :exec
UPDATE model_calls SET result = @result::text, took_ms = @took_ms::bigint, input_tokens = @input_tokens, cached_tokens = @cached_tokens,
    output_tokens = @output_tokens, cost = @cost
WHERE id = @id;

-- name: InterruptCalls :exec
UPDATE model_calls SET result = @result::text WHERE result IS NULL;

-- name: CallsBefore :many
-- An agent's, or all there are, before one of them or from the last one on, for one purpose
-- or for all; the latest first.
SELECT * FROM model_calls
WHERE (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id)) AND (@purpose::text = '' OR purpose = @purpose) AND (@before::bigint = 0 OR id < @before)
ORDER BY id DESC LIMIT @most;

-- name: CallTotals :many
-- What an agent's, or all, since some time come to, by purpose and model, the one with the latest
-- first. Nobody knows what those that are unpriced cost, though they came back; the sum is of
-- those that are priced.
SELECT purpose, provider, model, count(*) AS calls, count(*) FILTER (WHERE result <> 'ok') AS failed,
    count(*) FILTER (WHERE result = 'ok' AND cost IS NULL) AS unpriced, count(cost) AS priced,
    COALESCE(sum(cost), 0)::double precision AS cost,
    COALESCE(sum(input_tokens), 0)::bigint AS input_tokens, COALESCE(sum(output_tokens), 0)::bigint AS output_tokens
FROM model_calls WHERE (sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id)) AND began_at >= @since
GROUP BY purpose, provider, model ORDER BY max(id) DESC;

-- name: CallPurposes :many
-- What an agent, or anybody, has any for.
SELECT DISTINCT purpose FROM model_calls WHERE sqlc.narg(agent_id)::uuid IS NULL OR agent_id = sqlc.narg(agent_id) ORDER BY purpose;
