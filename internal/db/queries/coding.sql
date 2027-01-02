-- name: ClearCodingProblem :exec
-- The user has said something: it tries again.
UPDATE coding_agents SET problem = NULL WHERE id = @id AND problem IS NOT NULL;

-- name: StopCoding :one
-- Tells how many turns run. One without a process has nothing to stop but that its
-- conversation is to be made shorter, which is over at once then; nor has one whose
-- process rests and was given nothing.
WITH open AS (
    SELECT k.id FROM coding_compactions k WHERE k.coding_agent_id = @id AND k.ended_at IS NULL
), told AS (
    UPDATE coding_agents c SET stopping_at = CASE WHEN process_id = '' THEN stopping_at ELSE COALESCE(stopping_at, @now::timestamptz) END, revision = nextval('coding_revision')
    WHERE id = @id AND (EXISTS (SELECT FROM open)
      OR process_id <> '' AND (state ? 'given' OR EXISTS (SELECT FROM coding_turns t WHERE t.coding_agent_id = c.id AND t.state = 'running')))
), compactions AS (
    UPDATE coding_compactions k SET stopping = true, state = CASE WHEN c.process_id = '' THEN 'stopped' ELSE k.state END,
        ended_at = CASE WHEN c.process_id = '' THEN @now::timestamptz END, after_event_id = COALESCE(k.after_event_id, last_event_of(c.id))
    FROM coding_agents c WHERE c.id = k.coding_agent_id AND k.id IN (SELECT id FROM open)
)
SELECT count(*) FROM coding_turns r WHERE r.coding_agent_id = @id AND r.state = 'running';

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

-- name: InsertCodingAgent :execrows
-- None when the Space is gone.
INSERT INTO coding_agents (id, vendor, space_id, space_name, directory, model, effort, permission, language, own, standing, created_at)
SELECT @id, @vendor, s.id, s.name, @directory, @model, @effort, @permission, @language, @own, sqlc.narg(standing), @now
FROM spaces s WHERE s.id = @space_id::uuid;

-- name: ChangeCodingAgent :one
-- Not when that would change whether one in an agent's own Space asks: nobody
-- decides that but the machine. No row comes back without one in the room.
WITH changed AS (
    UPDATE coding_agents c SET model = @model, effort = @effort, permission = @permission
    FROM members m WHERE m.coding_agent_id = c.id AND m.conversation_id = @conversation_id AND m.left_at IS NULL AND (NOT c.own OR c.permission = @permission)
    RETURNING c.id
)
SELECT EXISTS (SELECT FROM changed) FROM members m WHERE m.conversation_id = @conversation_id AND m.coding_agent_id IS NOT NULL AND m.left_at IS NULL;

-- name: AskInstead :exec
-- One in an agent's own Space whose program cannot be let free there any more.
UPDATE coding_agents SET permission = 'config' WHERE id = @id AND own;

-- name: HasCodingAgent :one
SELECT EXISTS (SELECT FROM coding_agents WHERE id = @id);

-- name: MayCodeIn :one
-- Why a coding agent cannot work in a Space, or nothing when it can. No row comes
-- back when it is in another.
SELECT coding_shut(id) FROM coding_agents WHERE id = @id AND space_id = @space_id::uuid;

-- name: MayWorkForRoom :one
-- Why the user cannot do anything for a room in a Space, or nothing when they can. No
-- row comes back when the room works in another.
SELECT place_shut(id) FROM conversations WHERE id = @id AND space_id = @space_id::uuid;

-- name: HasCodingBegun :one
-- Whether it was ever told anything. Without that there is nothing it could have
-- forgotten: it has just come.
SELECT EXISTS (SELECT FROM deliveries d JOIN members m ON m.id = d.member_id WHERE m.coding_agent_id = @id AND d.state <> 'pending');

-- name: ProgramInRoom :one
-- The program of the coding agent in a room and the Space where it works. With how it
-- stood there when it came, if that is an agent's own.
SELECT c.id, c.vendor, c.space_id, c.standing FROM coding_agents c JOIN members m ON m.coding_agent_id = c.id
WHERE m.conversation_id = @conversation_id AND m.left_at IS NULL;

-- name: ListCodingDue :many
-- Those whose process has to be looked after, or whose conversation is to be made
-- shorter, or that something is said to and that could hear it. An agent that has said it
-- is told when that cannot be.
SELECT c.id FROM coding_agents c
JOIN members m ON m.coding_agent_id = c.id
JOIN conversations v ON v.id = m.conversation_id
WHERE c.process_id <> '' OR EXISTS (SELECT FROM coding_compactions k WHERE k.coding_agent_id = c.id AND k.ended_at IS NULL)
  OR (c.problem IS NULL AND v.archived_at IS NULL AND EXISTS (
    SELECT FROM deliveries d JOIN events e ON e.id = d.event_id
    WHERE d.member_id = m.id AND d.state = 'pending' AND d.wakes
      AND (coding_shut(c.id) = ''
        OR EXISTS (SELECT FROM members a JOIN agents g ON g.person_id = a.person_id WHERE a.id = e.author_id AND a.left_at IS NULL))));

-- name: GetCodingAgent :one
-- With the room it is in or was, why it cannot work there, if it cannot, whether it
-- has the connectors of its account there, and the agent that is there with it, or the
-- UUID that is all zeros. Beside one that was taken out there may be several, and of
-- these it is the first. With compaction the conversation is to be made shorter; that is
-- all zeros, too, when it is not.
SELECT sqlc.embed(c), m.id AS member_id, m.conversation_id, (v.archived_at IS NOT NULL)::boolean AS archived,
    coding_shut(c.id) AS shut, COALESCE(coding_connectors(c.space_id, c.vendor), 'config')::text AS connectors,
    COALESCE((SELECT a.person_id FROM members o JOIN agents a ON a.person_id = o.person_id
        WHERE o.conversation_id = m.conversation_id AND o.left_at IS NULL ORDER BY o.joined_at, o.id LIMIT 1), '00000000-0000-0000-0000-000000000000')::uuid AS agent_id,
    COALESCE(k.id, '00000000-0000-0000-0000-000000000000')::uuid AS compaction, COALESCE(k.stopping, false)::boolean AS compaction_stopping, k.began_at AS compaction_began
FROM coding_agents c
JOIN members m ON m.coding_agent_id = c.id
JOIN conversations v ON v.id = m.conversation_id
LEFT JOIN coding_compactions k ON k.coding_agent_id = c.id AND k.ended_at IS NULL
WHERE c.id = @id;

-- name: CodingInbox :many
-- What was said that it has not taken, and by whom. Only what wakes is for it;
-- the rest it is given along with that. by_agent means that an agent said it, and
-- shared that one did or was told too: then the user and the coding agent were not
-- alone.
SELECT sqlc.embed(e), COALESCE(m.person_id, m.coding_agent_id) AS author, d.wakes,
    EXISTS (SELECT FROM agents g WHERE g.person_id = m.person_id) AS by_agent,
    EXISTS (SELECT FROM members a JOIN agents g ON g.person_id = a.person_id
        WHERE a.id = e.author_id OR a.id IN (SELECT o.member_id FROM deliveries o WHERE o.event_id = e.id)) AS shared
FROM deliveries d JOIN events e ON e.id = d.event_id LEFT JOIN members m ON m.id = e.author_id
WHERE d.member_id = @member_id AND d.state = 'pending'
ORDER BY e.id;

-- name: LockCodingAgent :exec
-- For whatever changes something of it that pages follow by its number.
SELECT 1 FROM coding_agents WHERE id = @id FOR NO KEY UPDATE;

-- name: SaveCodingAgent :exec
-- All that only its host changes. shown says that a page has something new.
UPDATE coding_agents SET session_id = @session_id, process_id = @process_id, read_offset = @read_offset, state = @state, grants = @grants,
    context_tokens = @context_tokens, context_window = @context_window, context_limit = @context_limit,
    stopping_at = CASE WHEN @stopped::boolean THEN NULL ELSE stopping_at END,
    revision = CASE WHEN @shown::boolean THEN nextval('coding_revision') ELSE revision END
WHERE id = @id;

-- name: SetCodingProblem :execrows
-- Unless something else has been said meanwhile, with which it tries again.
UPDATE coding_agents SET problem = @problem
WHERE id = @id AND NOT EXISTS (SELECT FROM deliveries d WHERE d.member_id = @member_id AND d.state = 'pending' AND d.event_id > @known);

-- name: BeginCodingTurn :exec
-- After the one before, whatever the clock says.
INSERT INTO coding_turns (id, coding_agent_id, model, effort, permission, state, started_at)
SELECT @id, @coding_agent_id, @model, @effort, @permission, 'running', GREATEST(@now::timestamptz, max(t.started_at) + interval '1 microsecond')
FROM coding_turns t WHERE t.coding_agent_id = @coding_agent_id
ON CONFLICT DO NOTHING;

-- name: EndCodingTurn :execrows
-- asked_by are the members whose words went into it.
UPDATE coding_turns t SET state = @state, problem = @problem, ended_at = @now::timestamptz,
    asked_by_user = EXISTS (SELECT FROM members m JOIN persons p ON p.id = m.person_id WHERE m.id = ANY(@asked_by::uuid[]) AND p.kind = 'user'),
    after_event_id = (SELECT max(e.id) FROM events e WHERE e.conversation_id = @conversation_id)
WHERE t.id = @id AND t.coding_agent_id = @coding_agent_id AND t.state = 'running';

-- name: TurnBegan :one
SELECT started_at FROM coding_turns WHERE id = @id;

-- name: RunningTurns :many
SELECT id FROM coding_turns WHERE coding_agent_id = @coding_agent_id AND state = 'running';

-- name: PutCodingStep :exec
-- A step of a turn that is not there, or another's, is left out.
INSERT INTO coding_steps (turn_id, key, parent, kind, state, body, brief, started_at, ended_at)
SELECT t.id, @key, @parent, @kind, @state, @body, @brief, @now::timestamptz, CASE WHEN @state = 'running' THEN NULL ELSE @now::timestamptz END
FROM coding_turns t WHERE t.id = @turn_id AND t.coding_agent_id = @coding_agent_id
ON CONFLICT (turn_id, key) DO UPDATE SET parent = excluded.parent, kind = excluded.kind, state = excluded.state, body = excluded.body, brief = excluded.brief,
    ended_at = CASE WHEN excluded.ended_at IS NULL THEN NULL ELSE COALESCE(coding_steps.ended_at, excluded.ended_at) END, revision = nextval('coding_revision');

-- name: CountCommands :one
-- What a turn ran, its subagents too, and how many of these failed.
SELECT count(*) AS commands, count(*) FILTER (WHERE s.state = 'failed' OR (s.body->>'exit_code')::integer <> 0) AS failed
FROM coding_steps s WHERE s.turn_id = @turn_id AND s.kind = 'command';

-- name: ChangedFiles :many
-- What a turn changed with its tools, in the order it first did, and of how many
-- files these are the first.
SELECT (f.value->>'path')::text AS path, (array_agg(f.value->>'kind' ORDER BY s.id))[1]::text AS kind,
    sum((f.value->>'added')::integer)::integer AS added, sum((f.value->>'removed')::integer)::integer AS removed, count(*) OVER () AS total
FROM coding_steps s CROSS JOIN LATERAL jsonb_array_elements(s.brief->'files') f
WHERE s.turn_id = @turn_id AND s.kind = 'edit' AND s.state = 'done'
GROUP BY 1 ORDER BY min(s.id), 1 LIMIT @most;

-- name: TurnDirectory :one
-- The directory that a turn was in.
SELECT c.directory FROM coding_turns t JOIN coding_agents c ON c.id = t.coding_agent_id WHERE t.id = @id;

-- name: EndCodingSteps :execrows
-- The process is gone, and nobody can say any more how these went.
UPDATE coding_steps s SET state = @state, ended_at = @now::timestamptz, revision = nextval('coding_revision')
FROM coding_turns t WHERE t.id = s.turn_id AND t.coding_agent_id = @coding_agent_id AND s.state = 'running';

-- name: PutCodingTasks :exec
-- All that goes on beside its turns now, by the steps. One that is not there is left
-- out.
WITH goes AS (
    SELECT s.id, bool_and(g.can_end) AS can_end
    FROM (SELECT unnest(@turns::uuid[]) AS turn_id, unnest(@keys::text[]) AS key, unnest(@can_end::boolean[]) AS can_end) g
    JOIN coding_steps s ON s.turn_id = g.turn_id AND s.key = g.key
    JOIN coding_turns t ON t.id = s.turn_id AND t.coding_agent_id = @coding_agent_id
    GROUP BY s.id
), over AS (
    DELETE FROM coding_tasks k WHERE k.coding_agent_id = @coding_agent_id AND k.step_id NOT IN (SELECT id FROM goes)
)
INSERT INTO coding_tasks (step_id, coding_agent_id, can_end) SELECT id, @coding_agent_id, can_end FROM goes
ON CONFLICT (step_id) DO UPDATE SET can_end = excluded.can_end;

-- name: CodingTasksToEnd :many
-- What the user wants ended.
SELECT k.step_id, s.turn_id, s.key FROM coding_tasks k JOIN coding_steps s ON s.id = k.step_id
WHERE k.coding_agent_id = @coding_agent_id AND k.ending_at IS NOT NULL ORDER BY k.ending_at, k.step_id;

-- name: CodingTaskResisted :exec
UPDATE coding_tasks k SET ending_at = NULL, resisted = true
FROM coding_steps s WHERE s.id = k.step_id AND k.coding_agent_id = @coding_agent_id AND s.turn_id = @turn_id AND s.key = @key;

-- name: CodingAgentAt :one
-- The one in a room, and why nothing can be done for that where it works, if so.
SELECT m.coding_agent_id::uuid AS id, COALESCE(place_shut(m.conversation_id), 'gone')::text AS shut
FROM members m WHERE m.conversation_id = @conversation_id AND m.coding_agent_id IS NOT NULL AND m.left_at IS NULL;

-- name: EndCodingTasks :execrows
-- Once, however often it is asked for.
UPDATE coding_tasks SET ending_at = @now::timestamptz, resisted = false
WHERE coding_agent_id = @coding_agent_id AND step_id = ANY(@steps::bigint[]) AND can_end AND ending_at IS NULL;

-- name: AskCompaction :execrows
-- None when there is one already.
INSERT INTO coding_compactions (id, coding_agent_id, asked_at) VALUES (@id, @coding_agent_id, @now) ON CONFLICT DO NOTHING;

-- name: BeginCompaction :exec
UPDATE coding_compactions SET state = 'running', began_at = @now::timestamptz, after_event_id = last_event_of(coding_agent_id), tokens_before = @tokens
WHERE id = @id AND state = 'waiting';

-- name: EndCompaction :exec
UPDATE coding_compactions SET state = @state, problem = @problem, ended_at = @now::timestamptz, after_event_id = COALESCE(after_event_id, last_event_of(coding_agent_id))
WHERE id = @id AND ended_at IS NULL;

-- name: MeasureCompaction :exec
-- How long the conversation is now is what the last one left, as long as no turn has
-- made it longer.
UPDATE coding_compactions k SET tokens_after = @tokens
WHERE k.id = (SELECT l.id FROM coding_compactions l WHERE l.coding_agent_id = @coding_agent_id ORDER BY l.asked_at DESC, l.id DESC LIMIT 1)
  AND k.state = 'done' AND k.tokens_after = 0
  AND NOT EXISTS (SELECT FROM coding_turns t WHERE t.coding_agent_id = k.coding_agent_id AND t.started_at >= k.began_at);

-- name: OpenCompactions :many
SELECT * FROM coding_compactions WHERE coding_agent_id = ANY(@ids::uuid[]) AND ended_at IS NULL;

-- name: CompactionsBetween :many
-- In the order they were done: those from the beginning of one turn on, and before that
-- of another; from the first, or to the last, when it is not named.
SELECT k.* FROM coding_compactions k
WHERE k.coding_agent_id = ANY(@ids::uuid[])
  AND (sqlc.narg(since)::uuid IS NULL OR COALESCE(k.began_at, k.ended_at, k.asked_at) >= (SELECT t.started_at FROM coding_turns t WHERE t.id = sqlc.narg(since)))
  AND (sqlc.narg(before)::uuid IS NULL OR COALESCE(k.began_at, k.ended_at, k.asked_at) < (SELECT t.started_at FROM coding_turns t WHERE t.id = sqlc.narg(before)))
ORDER BY k.asked_at, k.id;

-- name: CodingTasksOf :many
-- What goes on, in the order it began. by_name is the subagent that began it, and
-- parent_id its step.
SELECT k.coding_agent_id, k.step_id, k.can_end, (k.ending_at IS NOT NULL)::boolean AS ending, k.resisted, s.turn_id, s.brief, s.started_at,
    COALESCE(p.id, 0)::bigint AS parent_id, COALESCE(p.brief->>'name', '')::text AS by_name
FROM coding_tasks k JOIN coding_steps s ON s.id = k.step_id
LEFT JOIN coding_steps p ON p.turn_id = s.turn_id AND p.key = s.parent AND s.parent <> ''
WHERE k.coding_agent_id = ANY(@ids::uuid[]) ORDER BY k.step_id;

-- name: PutCodingRequest :exec
INSERT INTO coding_requests (id, coding_agent_id, turn_id, body, asked_at)
VALUES (@id, @coding_agent_id, (SELECT t.id FROM coding_turns t WHERE t.id = @turn_id AND t.coding_agent_id = @coding_agent_id), @body, @now)
ON CONFLICT DO NOTHING;

-- name: GetCodingRequest :one
SELECT * FROM coding_requests WHERE id = @id;

-- name: DecideCodingRequest :one
-- Once. In a list it is a step of its turn.
WITH decided AS (
    UPDATE coding_requests r SET state = @state, reason = @reason, answered_at = @now::timestamptz
    WHERE r.id = @id AND r.state = 'waiting'
    RETURNING r.id, r.turn_id
), shown AS (
    UPDATE coding_steps s SET state = @step_state, ended_at = @now::timestamptz, revision = nextval('coding_revision')
    FROM decided d WHERE s.turn_id = d.turn_id AND s.key = 'asked:' || d.id
)
SELECT count(*) FROM decided;

-- name: ShowCodingChange :exec
UPDATE coding_agents SET revision = nextval('coding_revision') WHERE id = @id;

-- name: SettledRequests :many
-- Of some requests, those that do not wait any more.
SELECT id, state, reason FROM coding_requests WHERE id = ANY(@ids::uuid[]) AND state <> 'waiting' ORDER BY answered_at, id;

-- name: RecentPlaces :many
-- Where coding agents were put to work and rooms without one work, in every Space that no
-- agent has to itself. What an agent chose in its own Space is not for the user to see,
-- even once it is shared.
SELECT d.space_id::uuid AS space_id, d.directory::text AS directory FROM (
    SELECT c.space_id, c.directory, c.created_at FROM coding_agents c WHERE c.space_id IS NOT NULL AND NOT c.own
    UNION ALL
    SELECT v.space_id, v.directory, v.created_at FROM conversations v
    WHERE v.space_id IS NOT NULL AND NOT EXISTS (SELECT FROM members m WHERE m.conversation_id = v.id AND m.coding_agent_id IS NOT NULL)
) d WHERE NOT EXISTS (SELECT FROM space_grants g WHERE g.space_id = d.space_id AND g.mode = 'exclusive')
GROUP BY d.space_id, d.directory ORDER BY max(d.created_at) DESC LIMIT 50;

-- name: CodingAgentsIn :many
-- The coding agents in some conversations, for whoever watches those: one at most in
-- each. Those that were taken out are not among them.
SELECT sqlc.embed(c), m.conversation_id, COALESCE(s.name, c.space_name)::text AS space,
    coding_shut(c.id) AS shut
FROM coding_agents c JOIN members m ON m.coding_agent_id = c.id LEFT JOIN spaces s ON s.id = c.space_id
WHERE m.conversation_id = ANY(@ids::uuid[]) AND m.left_at IS NULL;

-- name: FormerCodingAgents :many
-- Those that were taken out of some conversations, in the order they came.
SELECT m.conversation_id, c.id, c.vendor, c.revision FROM members m JOIN coding_agents c ON c.id = m.coding_agent_id
WHERE m.conversation_id = ANY(@ids::uuid[]) AND m.left_at IS NOT NULL ORDER BY m.joined_at, m.id;

-- name: WaitingRequests :many
-- With the step each is in its turn, or 0.
SELECT sqlc.embed(r), COALESCE(s.id, 0)::bigint AS step_id
FROM coding_requests r LEFT JOIN coding_steps s ON s.turn_id = r.turn_id AND s.key = 'asked:' || r.id
WHERE r.coding_agent_id = ANY(@ids::uuid[]) AND r.state = 'waiting' ORDER BY r.asked_at, r.id;

-- name: AskedRequests :many
-- What some coding agents asked, the latest first: what is before one when it is named.
-- With the step each is in its turn, or 0, and how many there are of all.
SELECT sqlc.embed(r), COALESCE(s.id, 0)::bigint AS step_id,
    (SELECT count(*) FROM coding_requests a WHERE a.coding_agent_id = ANY(@ids::uuid[]))::integer AS asked
FROM coding_requests r LEFT JOIN coding_steps s ON s.turn_id = r.turn_id AND s.key = 'asked:' || r.id
WHERE r.coding_agent_id = ANY(@ids::uuid[])
  AND (sqlc.narg(before)::uuid IS NULL OR (r.asked_at, r.id) < (SELECT b.asked_at, b.id FROM coding_requests b WHERE b.id = sqlc.narg(before)))
ORDER BY r.asked_at DESC, r.id DESC
LIMIT @most;

-- name: CodingTurns :many
-- The latest first: those before one when it is named, or only those that run.
-- Counted are its own steps without what the user had to do with, and the files
-- it changed with its tools.
SELECT sqlc.embed(t), n.steps, n.files, n.added, n.removed
FROM coding_turns t
CROSS JOIN LATERAL (
    SELECT (count(DISTINCT s.id) FILTER (WHERE s.parent = '' AND s.kind NOT IN ('heard', 'asked')))::integer AS steps, count(DISTINCT f.value->>'path')::integer AS files,
        COALESCE(sum((f.value->>'added')::integer), 0)::integer AS added, COALESCE(sum((f.value->>'removed')::integer), 0)::integer AS removed
    FROM coding_steps s
    LEFT JOIN LATERAL jsonb_array_elements(CASE WHEN s.kind = 'edit' AND s.state = 'done' THEN s.brief->'files' END) f ON true
    WHERE s.turn_id = t.id
) n
WHERE t.coding_agent_id = ANY(@ids::uuid[]) AND (NOT @running::boolean OR t.state = 'running')
  AND (sqlc.narg(before)::uuid IS NULL OR (t.started_at, t.id) < (SELECT b.started_at, b.id FROM coding_turns b WHERE b.id = sqlc.narg(before)))
ORDER BY t.started_at DESC, t.id DESC
LIMIT @most;

-- name: StepsUnderWay :many
-- What some turns are at: the steps of their own that run, and all subagents that were
-- sent out in them, whether these run or not.
SELECT id, turn_id, state, brief, started_at, ended_at FROM coding_steps
WHERE turn_id = ANY(@turns::uuid[]) AND parent = '' AND (kind = 'agent' OR state = 'running' AND kind <> 'asked')
ORDER BY id;

-- name: AgentsSentOut :many
-- The subagents that coding agents themselves sent out in some turns.
SELECT id, turn_id, state, brief, started_at, ended_at FROM coding_steps
WHERE turn_id = ANY(@turns::uuid[]) AND parent = '' AND kind = 'agent'
ORDER BY id;

-- name: CodingSteps :many
-- In the order they began, with the id of the step each belongs to.
SELECT s.id, s.state, s.brief, s.started_at, s.ended_at, s.revision, COALESCE(p.id, 0)::bigint AS parent_id
FROM coding_steps s LEFT JOIN coding_steps p ON p.turn_id = s.turn_id AND p.key = s.parent AND s.parent <> ''
WHERE s.turn_id = @turn_id AND s.revision > @after
ORDER BY s.id;

-- name: CodingStep :one
SELECT s.id, s.state, s.body, s.started_at, s.ended_at, COALESCE(p.id, 0)::bigint AS parent_id
FROM coding_steps s LEFT JOIN coding_steps p ON p.turn_id = s.turn_id AND p.key = s.parent AND s.parent <> ''
WHERE s.id = @id;

-- name: CodingRequests :many
SELECT * FROM coding_requests WHERE id = ANY(@ids::uuid[]);

-- name: FindCodingTurn :one
-- By as much of its id as an agent is told.
SELECT sqlc.embed(t), c.vendor, c.directory FROM coding_turns t
JOIN coding_agents c ON c.id = t.coding_agent_id
JOIN members m ON m.coding_agent_id = c.id
WHERE m.conversation_id = @conversation_id AND starts_with(t.id::text, @id::text)
ORDER BY t.started_at DESC LIMIT 1;

-- name: CodingStepsBefore :many
-- The latest first, with all there is of each, but without what the vendor shows
-- of its thinking; before is 0 for the end of the turn.
SELECT s.id, s.state, s.body, (s.parent <> '')::boolean AS inner_step, r.body AS request, COALESCE(r.state, '')::text AS answer, COALESCE(r.reason, '')::text AS reason
FROM coding_steps s LEFT JOIN coding_requests r ON r.turn_id = s.turn_id AND s.key = 'asked:' || r.id
WHERE s.turn_id = @turn_id AND s.kind <> 'thought' AND (@before::bigint = 0 OR s.id < @before)
ORDER BY s.id DESC LIMIT @most;

-- name: CodingEdits :many
-- The files that a coding agent and those it sent out changed with their tools, the
-- first change first: of all files, or of the one named. With each the step that a
-- page shows for it, which is that of the subagent that did it. A path that is cut
-- short in the brief is none.
SELECT s.id, COALESCE(p.id, s.id)::bigint AS shown, s.turn_id, COALESCE(s.ended_at, s.started_at)::timestamptz AS at,
    (f.value->>'path')::text AS path, COALESCE(f.value->>'kind', '')::text AS kind
FROM coding_turns t
JOIN coding_steps s ON s.turn_id = t.id
LEFT JOIN coding_steps p ON p.turn_id = s.turn_id AND p.key = s.parent AND s.parent <> ''
CROSS JOIN LATERAL jsonb_array_elements(CASE WHEN jsonb_typeof(s.brief->'files') = 'array' THEN s.brief->'files' END) WITH ORDINALITY f(value, place)
WHERE t.coding_agent_id = @id AND s.kind = 'edit' AND s.state = 'done'
  AND f.value->>'path' <> '' AND f.value->>'path' NOT LIKE '%…'
  AND (@path::text = '' OR f.value->>'path' = @path)
ORDER BY s.id, f.place;

-- name: CodingWhereabouts :many
-- What the last steps of a coding agent's own, not of those it sent out, tell of
-- where it was, the last first.
SELECT s.kind, s.state, COALESCE(s.brief->>'command', '')::text AS command, COALESCE(s.brief->>'directory', '')::text AS directory,
    ARRAY(SELECT f.value->>'path' FROM jsonb_array_elements(CASE WHEN jsonb_typeof(s.brief->'files') = 'array' THEN s.brief->'files' END) f)::text[] AS paths
FROM coding_turns t JOIN coding_steps s ON s.turn_id = t.id
WHERE t.coding_agent_id = @id AND s.parent = '' AND s.kind IN ('command', 'edit') AND s.state IN ('done', 'failed', 'stopped', 'running')
ORDER BY s.id DESC LIMIT 2000;

-- name: CodingEditsWhole :many
-- What some steps did to a file, with their diffs.
SELECT s.id, f.value::jsonb AS file FROM coding_steps s CROSS JOIN LATERAL jsonb_array_elements(s.body->'files') WITH ORDINALITY f(value, place)
WHERE s.id = ANY(@ids::bigint[]) AND f.value->>'path' = @path::text ORDER BY s.id, f.place;
