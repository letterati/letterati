-- name: QueueJob :exec
-- What is there already for the same is not done twice.
INSERT INTO background_jobs (kind, agent_id, about, due_at, expires_at) VALUES (@kind, sqlc.narg(agent_id), @about, @now, @expires_at)
ON CONFLICT (kind, about) DO NOTHING;

-- name: LeaveJobs :many
-- Takes away what came too late, but for what is being done.
DELETE FROM background_jobs WHERE expires_at <= @now AND id <> ALL(@running::bigint[]) RETURNING id, kind, tries;

-- name: NextJobs :many
-- What is to be done of the kinds there are, the first due first, but for what is being done
-- and what is for an agent that is dormant.
SELECT j.* FROM background_jobs j LEFT JOIN agents a ON a.person_id = j.agent_id
WHERE j.kind = ANY(@kinds::text[]) AND a.dormant_since IS NULL AND j.id <> ALL(@running::bigint[])
ORDER BY j.due_at, j.id LIMIT @most;

-- name: DelayJob :exec
UPDATE background_jobs SET tries = tries + 1, due_at = @due_at WHERE id = @id;

-- name: EndJob :execrows
DELETE FROM background_jobs WHERE id = @id;
