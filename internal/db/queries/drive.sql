-- name: DriveFile :one
SELECT sqlc.embed(d), f.size, f.type FROM drive_files d JOIN files f ON f.id = d.file_id
WHERE d.agent_id = @agent_id AND d.path = @path;

-- name: DriveFiles :many
-- All below a directory, which ends with a slash; an empty one is the top.
SELECT sqlc.embed(d), f.size, f.type FROM drive_files d JOIN files f ON f.id = d.file_id
WHERE d.agent_id = @agent_id AND starts_with(d.path, @below)
ORDER BY d.path COLLATE "C";

-- name: HasDriveFiles :one
SELECT EXISTS (SELECT FROM drive_files d
WHERE d.agent_id = @agent_id AND starts_with(d.path, @below));

-- name: DriveFileAmong :one
-- One of these paths that is a file.
SELECT d.path FROM drive_files d
WHERE d.agent_id = @agent_id AND d.path = ANY(@paths::text[])
ORDER BY d.path LIMIT 1;

-- name: PutDriveFile :exec
INSERT INTO drive_files (agent_id, path, file_id, modified_at) VALUES (@agent_id, @path, @file_id, @now);

-- name: MoveDriveFile :exec
-- What it is called when somebody takes it out is the last part of the path.
WITH moved AS (UPDATE drive_files SET path = @path WHERE file_id = @file_id RETURNING file_id)
UPDATE files SET name = @name WHERE id IN (SELECT file_id FROM moved);

-- name: MoveDriveDirectory :exec
-- What is in one of all agents goes into another. Where something is in the way there, it
-- comes to stand in a directory of that one which is called as it was.
UPDATE drive_files d SET path = CASE WHEN EXISTS (
    SELECT FROM drive_files o WHERE o.agent_id = d.agent_id AND (
        o.path = @kept::text || substr(d.path, length(@directory::text) + 1)
        OR starts_with(o.path, @kept || substr(d.path, length(@directory) + 1) || '/')
        OR starts_with(@kept || substr(d.path, length(@directory) + 1), o.path || '/'))
    ) THEN @kept || '/' || d.path ELSE @kept || substr(d.path, length(@directory) + 1) END
WHERE starts_with(d.path, @directory || '/');

-- name: DropDriveFile :exec
WITH dropped AS (DELETE FROM drive_files WHERE file_id = @file_id RETURNING file_id)
UPDATE files SET state = 'gone' WHERE id IN (SELECT file_id FROM dropped);

-- name: GiveUpDriveFiles :exec
-- When a first letter is taken back, before the agent is deleted.
WITH left_over AS (DELETE FROM drive_files WHERE agent_id = @agent_id RETURNING file_id)
UPDATE files SET state = 'gone' WHERE id IN (SELECT file_id FROM left_over);
