-- name: UserID :one
SELECT id FROM persons WHERE kind = 'user';

-- name: Avatars :many
-- All versions of somebody's avatar, the newest first.
SELECT * FROM avatars WHERE person_id = @person_id ORDER BY version DESC;

-- name: AddAvatar :exec
INSERT INTO avatars (person_id, version, file_id, by_self, restored_from, created_at)
VALUES (@person_id, @version, sqlc.narg(file_id), @by_self, sqlc.narg(restored_from), @now);
