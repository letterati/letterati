-- name: ListSpaces :many
SELECT * FROM spaces ORDER BY created_at, id;

-- name: ListConnectors :many
-- What holds in each Space, chosen or not.
SELECT id, coding_connectors(id, 'codex')::text AS codex, coding_connectors(id, 'claude')::text AS claude FROM spaces;

-- name: SetConnectors :execrows
UPDATE spaces SET
    codex_connectors = CASE WHEN @vendor::text = 'codex' THEN @connectors::text ELSE codex_connectors END,
    claude_connectors = CASE WHEN @vendor = 'claude' THEN @connectors ELSE claude_connectors END
WHERE id = @id;

-- name: ForgetConnectors :exec
-- What the user chose for a machine of their own is not for one that an agent has to
-- itself.
UPDATE spaces SET codex_connectors = NULL, claude_connectors = NULL WHERE id = @id;

-- name: GetSpace :one
SELECT * FROM spaces WHERE id = @id;

-- name: LockSpace :one
-- Whoever changes a Space or who has it does so one after another. The lock
-- lets a command be written down meanwhile, which refers to the row.
SELECT * FROM spaces WHERE id = @id FOR NO KEY UPDATE;

-- name: InsertSpace :exec
INSERT INTO spaces (id, name, kind, config, private_key, created_at)
VALUES (@id, @name, @kind, @config, @private_key, @now);

-- name: InsertContainer :execrows
-- Nothing when the name is taken.
INSERT INTO spaces (id, name, kind, config, created_at) VALUES (@id, @name, 'container', @config, @now)
ON CONFLICT (lower(name)) DO NOTHING;

-- name: RenameSpaceIfFree :execrows
UPDATE spaces s SET name = @name
WHERE s.id = @id AND NOT EXISTS (SELECT FROM spaces o WHERE o.id <> s.id AND lower(o.name) = lower(@name));

-- name: ListMachinesOfLetter :many
-- Those that came with an agent's first letter, as long as it alone has them
-- and nothing was run there.
SELECT s.id FROM spaces s
WHERE COALESCE(s.config -> 'container', s.config -> 'kibotos') ->> 'letter' = (@agent_id::uuid)::text
  AND EXISTS (SELECT FROM space_grants g WHERE g.space_id = s.id AND g.agent_id = @agent_id)
  AND NOT EXISTS (SELECT FROM space_grants g WHERE g.space_id = s.id AND g.agent_id <> @agent_id)
  AND NOT EXISTS (SELECT FROM space_commands p WHERE p.space_id = s.id)
  AND NOT EXISTS (SELECT FROM coding_agents c WHERE c.space_id = s.id)
  AND NOT EXISTS (SELECT FROM conversations v WHERE v.space_id = s.id)
ORDER BY s.created_at
FOR NO KEY UPDATE;

-- name: AddContainerCleanup :exec
-- What a deleted Space has left, until ForgetContainerCleanup.
INSERT INTO container_cleanups (space_id, since) VALUES (@space_id, @now);

-- name: ListContainerCleanups :many
SELECT space_id FROM container_cleanups ORDER BY since, space_id;

-- name: ForgetContainerCleanup :exec
DELETE FROM container_cleanups WHERE space_id = @space_id;

-- name: UpdateSpace :exec
UPDATE spaces SET name = @name, enabled = @enabled, config = @config, private_key = @private_key WHERE id = @id;

-- name: DeleteSpace :exec
DELETE FROM spaces WHERE id = @id;

-- name: ListGrants :many
SELECT * FROM space_grants ORDER BY space_id, created_at, agent_id;

-- name: ListGrantsOf :many
SELECT * FROM space_grants WHERE space_id = @space_id;

-- name: HasSpace :one
SELECT EXISTS (SELECT FROM space_grants WHERE agent_id = @agent_id);

-- name: GetGrant :one
SELECT * FROM space_grants WHERE space_id = @space_id AND agent_id = @agent_id;

-- name: HoldGrant :one
-- Whoever takes the Space back waits until this transaction is over.
SELECT mode FROM space_grants WHERE space_id = @space_id AND agent_id = @agent_id FOR SHARE;

-- name: ListSpacesOf :many
-- The main one first, then the oldest.
SELECT sqlc.embed(s), sqlc.embed(g)
FROM space_grants g
JOIN spaces s ON s.id = g.space_id
WHERE g.agent_id = @agent_id
ORDER BY g.main DESC, g.created_at, s.id;

-- name: HasExclusiveSpace :one
SELECT EXISTS (SELECT FROM space_grants WHERE agent_id = @agent_id AND mode = 'exclusive');

-- name: HoldAgent :one
-- Nobody parts from the agent until this transaction is over. It comes before
-- the grant, as it does for whoever gives a Space.
SELECT dormant_since FROM agents WHERE person_id = @person_id FOR SHARE;

-- name: IsResting :one
-- Whether a Space is a machine of the core's own making that an agent has to itself
-- which is dormant.
SELECT EXISTS (
    SELECT FROM spaces s JOIN space_grants g ON g.space_id = s.id JOIN agents a ON a.person_id = g.agent_id
    WHERE s.id = @id AND s.kind IN ('container', 'kibotos') AND g.mode = 'exclusive' AND a.dormant_since IS NOT NULL
);

-- name: PutGrant :exec
INSERT INTO space_grants (space_id, agent_id, mode, note, main, created_at)
VALUES (@space_id, @agent_id, @mode, @note, @main, @now)
ON CONFLICT (space_id, agent_id) DO UPDATE SET mode = excluded.mode, note = excluded.note, main = excluded.main;

-- name: DeleteGrant :execrows
DELETE FROM space_grants WHERE space_id = @space_id AND agent_id = @agent_id;

-- name: DeleteSharedGrants :many
-- What an agent has as a guest, for when it parts from the user. It returns what
-- these Spaces are called.
WITH gone AS (DELETE FROM space_grants WHERE agent_id = @agent_id AND mode = 'authorized' RETURNING space_id, created_at)
SELECT g.space_id, s.name FROM gone g JOIN spaces s ON s.id = g.space_id ORDER BY g.created_at, s.id;

-- name: DeleteGrants :exec
DELETE FROM space_grants WHERE space_id = @space_id;

-- name: ClearMain :exec
UPDATE space_grants SET main = false WHERE agent_id = @agent_id AND main;

-- name: SetMain :exec
-- After ClearMain: the index is checked row by row, so one statement that
-- moves it could clash with itself.
UPDATE space_grants SET main = true WHERE space_id = @space_id AND agent_id = @agent_id;

-- name: RecordProcess :exec
INSERT INTO space_commands (space_id, process_id, agent_id, started_at)
VALUES (@space_id, @process_id, @agent_id, @now)
ON CONFLICT DO NOTHING;

-- name: OwnsProcess :one
SELECT EXISTS (
    SELECT FROM space_commands
    WHERE space_id = @space_id AND process_id = @process_id AND agent_id = @agent_id::uuid AND NOT ending
);

-- name: ListProcessesOf :many
SELECT process_id FROM space_commands
WHERE space_id = @space_id AND agent_id = @agent_id::uuid AND NOT ending;

-- name: ListProcessesIn :many
SELECT process_id FROM space_commands WHERE space_id = @space_id;

-- name: ListEndingProcesses :many
SELECT process_id FROM space_commands WHERE space_id = @space_id AND (ending OR agent_id IS NULL AND NOT by_user);

-- name: CountEndingProcesses :many
SELECT space_id, count(*)::integer AS ending FROM space_commands
WHERE ending OR agent_id IS NULL AND NOT by_user
GROUP BY space_id;

-- name: ListOldProcesses :many
SELECT process_id FROM space_commands WHERE space_id = @space_id AND started_at < @before;

-- name: EndProcessesOf :exec
UPDATE space_commands SET ending = true WHERE space_id = @space_id AND agent_id = @agent_id::uuid;

-- name: StopProcessesOf :exec
-- Those of an agent that are over are among them: only their machines know.
UPDATE space_commands SET stopping = true WHERE agent_id = @agent_id::uuid AND NOT ending;

-- name: StopProcess :exec
-- One that is over is none the worse for it.
UPDATE space_commands SET stopping = true WHERE space_id = @space_id AND process_id = @process_id AND NOT ending;

-- name: ForgetBackgroundOf :exec
-- Nobody tells an agent any more how these end: it is told of all of them at once
-- when it meets the user again.
DELETE FROM background_commands b USING members m WHERE m.id = b.member_id AND m.person_id = @agent_id::uuid;

-- name: ForgetProgramsOf :exec
-- The same of its programs.
DELETE FROM background_programs b USING members m WHERE m.id = b.member_id AND m.person_id = @agent_id::uuid;

-- name: ListStoppingProcesses :many
SELECT process_id FROM space_commands WHERE space_id = @space_id AND stopping AND NOT ending;

-- name: MarkStopped :exec
UPDATE space_commands SET stopping = false WHERE space_id = @space_id AND process_id = ANY (@process_ids::text[]);

-- name: ForgetProcesses :exec
DELETE FROM space_commands WHERE space_id = @space_id AND process_id = ANY (@process_ids::text[]);

-- name: HoldSpace :one
-- Whoever changes who has the Space waits until this transaction is over.
SELECT id FROM spaces WHERE id = @id FOR SHARE;

-- name: IsExclusive :one
-- Whether an agent has a Space to itself. No row comes back without a Space.
SELECT EXISTS (SELECT FROM space_grants g WHERE g.space_id = s.id AND g.mode = 'exclusive') FROM spaces s WHERE s.id = @id;

-- name: HasToItself :one
-- Whether an agent that is not dormant has a Space to itself.
SELECT EXISTS (SELECT FROM space_grants g JOIN agents a ON a.person_id = g.agent_id
    WHERE g.space_id = @space_id AND g.agent_id = @agent_id AND g.mode = 'exclusive' AND a.dormant_since IS NULL);

-- name: RecordUserProcess :exec
INSERT INTO space_commands (space_id, process_id, by_user, started_at)
VALUES (@space_id, @process_id, true, @now)
ON CONFLICT DO NOTHING;

-- name: IsUserProcess :one
-- Also of one that has to end: nobody else waits for that.
SELECT EXISTS (SELECT FROM space_commands WHERE space_id = @space_id AND process_id = @process_id AND by_user);

-- name: ListUserProcessesIn :many
SELECT process_id FROM space_commands WHERE space_id = @space_id AND by_user AND NOT ending;

-- name: EndUserProcesses :exec
UPDATE space_commands SET ending = true WHERE space_id = @space_id AND by_user;

-- name: AbandonProcess :exec
UPDATE space_commands SET ending = true WHERE space_id = @space_id AND process_id = @process_id AND by_user;

-- name: KeepSpaceName :exec
-- Before a Space is deleted, for the rooms that stay.
WITH rooms AS (
    UPDATE conversations v SET space_name = s.name FROM spaces s WHERE s.id = @id AND v.space_id = s.id
)
UPDATE coding_agents c SET space_name = s.name FROM spaces s WHERE s.id = @id AND c.space_id = s.id;

-- name: ProcessOf :one
-- Where an agent started a command. ending says that the Space was taken back
-- since.
SELECT p.space_id, s.name, p.ending FROM space_commands p JOIN spaces s ON s.id = p.space_id
WHERE p.process_id = @process_id AND p.agent_id = @agent_id::uuid
ORDER BY p.started_at DESC
LIMIT 1;

-- name: PutInBackground :exec
INSERT INTO background_commands (process_id, space_id, space_name, command, member_id, started_at)
VALUES (@process_id, @space_id, @space_name, @command, @member_id, @now)
ON CONFLICT DO NOTHING;

-- name: TakeFromBackground :execrows
-- Whoever deletes the row tells the agent how the command ended.
DELETE FROM background_commands WHERE space_id = @space_id AND process_id = @process_id;

-- name: ListBackground :many
SELECT sqlc.embed(b), m.person_id::uuid AS agent_id
FROM background_commands b JOIN members m ON m.id = b.member_id
ORDER BY b.started_at, b.process_id;

-- name: PutProgramInBackground :exec
INSERT INTO background_programs (process_id, member_id, step, place, code, started_at)
VALUES (@process_id, @member_id, @step, @place, @code, @started_at);

-- name: TakeProgramFromBackground :execrows
-- Whoever deletes the row tells the agent how the program ended.
DELETE FROM background_programs WHERE process_id = @process_id;

-- name: ListBackgroundPrograms :many
SELECT * FROM background_programs ORDER BY started_at, process_id;

-- name: CountProgramsIn :one
-- How many go on in a conversation, but for those of one of its members.
SELECT count(*) FROM background_programs b JOIN members m ON m.id = b.member_id
WHERE m.conversation_id = @conversation_id AND m.id <> @but::uuid;

-- name: LogAction :one
-- No row comes back when the Space is gone.
INSERT INTO space_log (space_id, agent_id, member_id, call_id, kind, what, cut, directory, input, started_at)
SELECT s.id, @agent_id, @member_id, @call_id, @kind, @what, @cut, @directory, @input, @now
FROM spaces s WHERE s.id = @space_id
RETURNING id;

-- name: EndAction :execrows
-- Once: what is known of an end stays.
UPDATE space_log
SET state = @state, exit_code = @exit_code, reason = @reason, output = @output, output_cut = @output_cut,
    ended_at = sqlc.narg('ended_at'), what = COALESCE(sqlc.narg('what'), what)
WHERE id = @id AND state = 'running';

-- name: ListRunningActions :many
SELECT id, space_id, call_id, kind, started_at FROM space_log WHERE state = 'running' ORDER BY id;

-- name: ListActions :many
-- The newest first, of one agent when it is named. A command can be a whole
-- script, so only its beginning.
SELECT id, agent_id, kind, left(what, 400)::text AS what, state, exit_code, started_at, ended_at
FROM space_log
WHERE space_id = @space_id AND (sqlc.narg('agent_id')::uuid IS NULL OR agent_id = sqlc.narg('agent_id'))
  AND (@before::bigint = 0 OR id < @before)
ORDER BY id DESC
LIMIT @most;

-- name: ListActors :many
-- Who did something in a Space, the oldest first.
SELECT a.person_id FROM agents a JOIN persons p ON p.id = a.person_id
WHERE EXISTS (SELECT FROM space_log l WHERE l.space_id = @space_id AND l.agent_id = a.person_id)
ORDER BY p.created_at, p.id;

-- name: GetAction :one
-- With the room it was done from; main says that it was the agent's own
-- conversation with the user.
SELECT sqlc.embed(l), c.id AS conversation_id, c.topic, EXISTS (SELECT FROM agents a WHERE a.main_conversation_id = c.id) AS main
FROM space_log l
JOIN members m ON m.id = l.member_id
JOIN conversations c ON c.id = m.conversation_id
WHERE l.id = @id;

-- name: AgentsIn :many
-- Who may use a Space, with what they go by there.
SELECT p.id, p.name, COALESCE(a.handle, '')::text AS handle, a.main_conversation_id, (a.goodbye_at IS NOT NULL)::boolean AS parting, s.name AS space
FROM space_grants g
JOIN spaces s ON s.id = g.space_id
JOIN agents a ON a.person_id = g.agent_id
JOIN persons p ON p.id = g.agent_id
WHERE g.space_id = @space_id
ORDER BY p.created_at, p.id;

-- name: PresentIn :one
-- An agent as a member of a conversation that it is in now.
SELECT m.id AS member_id, (c.archived_at IS NOT NULL)::boolean AS archived
FROM members m JOIN conversations c ON c.id = m.conversation_id
WHERE m.conversation_id = @conversation_id AND m.person_id = @person_id::uuid AND m.left_at IS NULL;

