-- name: ClearCodingProblem :exec
-- The user has said something: it tries again.
UPDATE coding_agents SET problem = NULL WHERE id = @id AND problem IS NOT NULL;

-- name: StopCoding :one
-- Tells how many turns run. One without a process has nothing to stop.
WITH told AS (
    UPDATE coding_agents SET stopping_at = COALESCE(stopping_at, @now::timestamptz), revision = nextval('coding_revision')
    WHERE id = @id AND process_id <> ''
)
SELECT count(*) FROM coding_turns WHERE coding_agent_id = @id AND state = 'running';

-- name: WithdrawRequests :exec
-- Whoever calls this holds the row in coding_agents. In a list, a request is a
-- step of its turn.
WITH gone AS (
    UPDATE coding_requests SET state = 'gone', answered_at = @now::timestamptz
    WHERE coding_agent_id = @coding_agent_id AND state = 'waiting'
    RETURNING id, turn_id
)
UPDATE coding_steps s SET state = 'stopped', ended_at = @now::timestamptz, revision = nextval('coding_revision')
FROM gone g WHERE s.turn_id = g.turn_id AND s.key = 'asked:' || g.id;
