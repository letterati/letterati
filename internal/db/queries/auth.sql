-- name: PutLoginCode :execrows
INSERT INTO login_code (code_hash, expires_at)
VALUES (@code_hash, @expires_at)
ON CONFLICT (singleton) DO UPDATE SET code_hash = excluded.code_hash, expires_at = excluded.expires_at
WHERE excluded.expires_at IS NOT NULL OR login_code.expires_at IS NULL OR login_code.expires_at <= @now::timestamptz;

-- name: UseLoginCode :execrows
DELETE FROM login_code
WHERE code_hash = @code_hash AND (expires_at IS NULL OR expires_at > @now::timestamptz);

-- name: ClaimInstallation :exec
UPDATE installation SET claimed_at = @now::timestamptz WHERE claimed_at IS NULL;

-- name: InsertWebSession :exec
INSERT INTO web_sessions (token_hash, created_at, expires_at, proved_at)
VALUES (@token_hash, @created_at, @expires_at, @created_at);

-- name: WebSessionExpiry :one
SELECT expires_at FROM web_sessions
WHERE token_hash = @token_hash AND expires_at > @now::timestamptz;

-- name: WebSessionProved :one
-- When it was proved last in a session that this is the user.
SELECT proved_at FROM web_sessions
WHERE token_hash = @token_hash AND expires_at > @now::timestamptz;

-- name: ProveWebSession :execrows
UPDATE web_sessions SET proved_at = @now::timestamptz
WHERE token_hash = @token_hash AND expires_at > @now;

-- name: RenewWebSession :exec
UPDATE web_sessions SET expires_at = @expires_at WHERE token_hash = @token_hash;

-- name: DeleteWebSession :exec
DELETE FROM web_sessions WHERE token_hash = @token_hash;

-- name: DeleteExpiredWebSessions :exec
DELETE FROM web_sessions WHERE expires_at <= @now::timestamptz;
