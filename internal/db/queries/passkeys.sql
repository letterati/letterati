-- name: ListPasskeys :many
SELECT * FROM passkeys ORDER BY created_at, id;

-- name: ListPasskeysAt :many
-- Those that a browser has for a host.
SELECT * FROM passkeys WHERE host = @host ORDER BY created_at, id;

-- name: HasPasskeyAt :one
SELECT EXISTS (SELECT FROM passkeys WHERE host = @host)::boolean;

-- name: AddPasskey :execrows
INSERT INTO passkeys (id, host, credential_id, credential, name, created_at)
VALUES (@id, @host, @credential_id, @credential, @name, @created_at)
ON CONFLICT (host, credential_id) DO NOTHING;

-- name: UsePasskey :execrows
UPDATE passkeys SET credential = @credential, last_used_at = @now::timestamptz
WHERE host = @host AND credential_id = @credential_id;

-- name: RenamePasskey :execrows
UPDATE passkeys SET name = @name WHERE id = @id;

-- name: DeletePasskey :one
DELETE FROM passkeys WHERE id = @id RETURNING *;
