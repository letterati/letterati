-- name: BeginJob :one
INSERT INTO jobs (agent_id, purpose, provider, model, began_at) VALUES (@agent_id, @purpose, @provider, @model, @now)
RETURNING id;

-- name: EndJob :exec
UPDATE jobs SET result = @result::text, took_ms = @took_ms::bigint, input_tokens = @input_tokens, cached_tokens = @cached_tokens,
    output_tokens = @output_tokens, cost = @cost
WHERE id = @id;

-- name: InterruptJobs :exec
UPDATE jobs SET result = @result::text WHERE result IS NULL;

-- name: JobsBefore :many
-- An agent's before one of them, or from the last one on, for one purpose or for all; the
-- latest first.
SELECT * FROM jobs
WHERE agent_id = @agent_id AND (@purpose::text = '' OR purpose = @purpose) AND (@before::bigint = 0 OR id < @before)
ORDER BY id DESC LIMIT @most;

-- name: JobTotals :many
-- What an agent's since some time come to, by purpose and model, the one with the latest
-- first. Nobody knows what those that are unpriced cost, though they came back; the sum is of
-- those that are priced.
SELECT purpose, provider, model, count(*) AS jobs, count(*) FILTER (WHERE result <> 'ok') AS failed,
    count(*) FILTER (WHERE result = 'ok' AND cost IS NULL) AS unpriced, count(cost) AS priced,
    COALESCE(sum(cost), 0)::double precision AS cost,
    COALESCE(sum(input_tokens), 0)::bigint AS input_tokens, COALESCE(sum(output_tokens), 0)::bigint AS output_tokens
FROM jobs WHERE agent_id = @agent_id AND began_at >= @since
GROUP BY purpose, provider, model ORDER BY max(id) DESC;

-- name: JobPurposes :many
-- What an agent has any for.
SELECT DISTINCT purpose FROM jobs WHERE agent_id = @agent_id ORDER BY purpose;
