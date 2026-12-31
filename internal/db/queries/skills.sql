-- name: LatestSkills :many
-- Every Skill an agent ever had as it is now, those that are deleted among them.
SELECT DISTINCT ON (name) * FROM skills WHERE agent_id = @agent_id ORDER BY name, version DESC;

-- name: LatestSkillFiles :many
SELECT f.name, f.path, f.file_id, f.mode, f.modified, k.size, k.sha256
FROM skill_files f JOIN files k ON k.id = f.file_id
WHERE f.agent_id = @agent_id AND f.version = (SELECT max(s.version) FROM skills s WHERE s.agent_id = f.agent_id AND s.name = f.name)
ORDER BY f.name, f.path;

-- name: SkillVersions :many
-- The newest first.
SELECT * FROM skills WHERE agent_id = @agent_id AND name = @name ORDER BY version DESC;

-- name: GetSkillFiles :many
SELECT f.path, f.file_id, k.size FROM skill_files f JOIN files k ON k.id = f.file_id
WHERE f.agent_id = @agent_id AND f.name = @name AND f.version = @version ORDER BY f.path COLLATE "C";

-- name: SkillVersionFiles :many
-- What was in every version of one. A file that did not change is the same row of files.
SELECT version, path, file_id, mode FROM skill_files
WHERE agent_id = @agent_id AND name = @name ORDER BY version, path COLLATE "C";

-- name: InsertSkill :exec
INSERT INTO skills (agent_id, name, version, description, deleted, created_at)
VALUES (@agent_id, @name, @version, @description, @deleted, @now);

-- name: InsertSkillFiles :exec
INSERT INTO skill_files (agent_id, name, version, path, file_id, mode, modified)
SELECT @agent_id, @name, @version, unnest(@paths::text[]), unnest(@file_ids::uuid[]), unnest(@modes::integer[]), unnest(@modified::bigint[]);

-- name: TouchSkillFiles :exec
-- They have another time there and are the same all the same.
UPDATE skill_files f SET modified = t.modified
FROM (SELECT unnest(@paths::text[]) AS path, unnest(@modified::bigint[]) AS modified) t
WHERE f.agent_id = @agent_id AND f.name = @name AND f.version = @version AND f.path = t.path;

-- name: GiveUpSkillFiles :exec
-- When a first letter is taken back, before the agent is deleted.
WITH left_over AS (DELETE FROM skill_files WHERE agent_id = @agent_id RETURNING file_id)
UPDATE files SET state = 'gone' WHERE id IN (SELECT file_id FROM left_over);

-- name: GetSkillSync :one
SELECT * FROM skill_syncs WHERE agent_id = @agent_id;

-- name: SetSkillMachine :exec
INSERT INTO skill_syncs (agent_id, machine, tried_at) VALUES (@agent_id, @machine, @now)
ON CONFLICT (agent_id) DO UPDATE SET machine = excluded.machine;

-- name: SkillsDone :exec
UPDATE skill_syncs SET machine = @machine, refused = @refused, problem = '', tried_at = @now, done_at = @now WHERE agent_id = @agent_id;

-- name: SkillsFailed :exec
INSERT INTO skill_syncs (agent_id, problem, tried_at) VALUES (@agent_id, @problem, @now)
ON CONFLICT (agent_id) DO UPDATE SET problem = excluded.problem, tried_at = excluded.tried_at;
