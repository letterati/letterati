-- name: GetKibotosAccount :one
SELECT * FROM kibotos_account;

-- name: PutKibotosAccount :exec
INSERT INTO kibotos_account (id, api_key, created_at) VALUES (@id, @api_key, @now)
ON CONFLICT (singleton) DO UPDATE SET id = excluded.id, api_key = excluded.api_key, created_at = excluded.created_at;

-- name: DeleteKibotosAccount :exec
DELETE FROM kibotos_account;

-- name: CountKibotosMachines :one
-- What needs the account: Spaces, and machines that are still to be deleted.
SELECT (SELECT count(*) FROM spaces WHERE kind = 'kibotos') AS spaces, (SELECT count(*) FROM workspace_cleanups) AS leaving;

-- name: GetFirstMachine :one
-- A container until something else is chosen.
SELECT COALESCE((SELECT first_machine FROM installation), 'container')::text;

-- name: SetFirstMachine :exec
UPDATE installation SET first_machine = @first_machine;

-- name: InsertKibotosSpace :execrows
-- Nothing when the name is taken.
INSERT INTO spaces (id, name, kind, config, used_at, created_at) VALUES (@id, @name, 'kibotos', @config, @now::timestamptz, @now::timestamptz)
ON CONFLICT (lower(name)) DO NOTHING;

-- name: UseSpace :exec
UPDATE spaces SET used_at = @at::timestamptz WHERE id = @id AND (used_at IS NULL OR used_at < @at::timestamptz);

-- name: IsSpaceNeeded :one
-- Whether the machine of a Space has a reason to run: that the user wants it to, or
-- that since a time somebody has used it, a command went on in the background or has
-- yet to be ended, or a coding agent was at work, made its conversation shorter or waited
-- for the user. Where it is still, nothing is left to be ended there, whatever has been
-- written down since that was looked at last.
SELECT (COALESCE(s.config -> 'kibotos' ->> 'always', 'false') = 'true' OR COALESCE(s.used_at > @since::timestamptz, false)
    OR EXISTS (SELECT FROM background_commands b WHERE b.space_id = s.id)
    OR NOT @still::boolean AND EXISTS (SELECT FROM space_commands p WHERE p.space_id = s.id AND (p.ending OR p.stopping OR p.agent_id IS NULL AND NOT p.by_user))
    OR EXISTS (SELECT FROM coding_agents c JOIN coding_turns t ON t.coding_agent_id = c.id
        WHERE c.space_id = s.id AND (t.state = 'running' OR t.ended_at > @since::timestamptz))
    OR EXISTS (SELECT FROM coding_agents c JOIN coding_compactions k ON k.coding_agent_id = c.id
        WHERE c.space_id = s.id AND (k.ended_at IS NULL OR k.ended_at > @since::timestamptz))
    OR EXISTS (SELECT FROM coding_agents c JOIN coding_requests r ON r.coding_agent_id = c.id WHERE c.space_id = s.id AND r.state = 'waiting'))::boolean
FROM spaces s WHERE s.id = @id;

-- name: ForgetEndedProcesses :exec
-- After the machine has stopped, whatever was to be ended there has.
DELETE FROM space_commands WHERE space_id = @space_id AND (ending OR agent_id IS NULL AND NOT by_user);

-- name: MarkAllStopped :exec
UPDATE space_commands SET stopping = false WHERE space_id = @space_id AND stopping;

-- name: AddWorkspaceCleanup :exec
-- What a deleted Space has left, until ForgetWorkspaceCleanup.
INSERT INTO workspace_cleanups (space_id, workspace_id, account_id, since) VALUES (@space_id, @workspace_id, @account_id, @now);

-- name: ListWorkspaceCleanups :many
SELECT * FROM workspace_cleanups ORDER BY since, space_id;

-- name: ForgetWorkspaceCleanup :exec
DELETE FROM workspace_cleanups WHERE space_id = @space_id;

-- name: ForgetWorkspaceCleanups :exec
-- All of them: the user gives them up with the account.
DELETE FROM workspace_cleanups;
