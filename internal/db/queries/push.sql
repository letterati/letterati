-- name: SetAwayMinutes :exec
UPDATE installation SET away_minutes = @minutes;

-- name: PushSecret :one
SELECT * FROM push_secrets WHERE name = @name;

-- name: PutPushSecret :exec
INSERT INTO push_secrets (name, sealed, made_at) VALUES (@name, @sealed, @now)
ON CONFLICT (name) DO UPDATE SET sealed = excluded.sealed, made_at = excluded.made_at;

-- name: PushDevices :many
-- The one registered last comes first.
SELECT sqlc.embed(d), push_reaches(d.id, @now) AS reaches FROM push_devices d ORDER BY d.created_at DESC, d.id;

-- name: PushDevice :one
SELECT * FROM push_devices WHERE id = @id FOR UPDATE;

-- name: PushDeviceAt :one
SELECT * FROM push_devices WHERE fingerprint = @fingerprint FOR UPDATE;

-- name: CountPushDevices :one
SELECT count(*) FROM push_devices;

-- name: AddPushDevice :exec
INSERT INTO push_devices (id, session, name, platform, fingerprint, subscription, expires_at, created_at)
VALUES (@id, @session, @name, @platform, @fingerprint, @subscription, sqlc.narg(expires_at), @now);

-- name: RenewPushDevice :exec
UPDATE push_devices SET session = @session, platform = @platform, fingerprint = @fingerprint, subscription = @subscription,
    expires_at = sqlc.narg(expires_at), enabled = true, gone = false, last_result = '', revision = revision + 1
WHERE id = @id;

-- name: ChangePushDevice :exec
UPDATE push_devices SET name = @name, enabled = @enabled, revision = revision + 1 WHERE id = @id;

-- name: DeletePushDevice :exec
DELETE FROM push_devices WHERE id = @id;

-- name: LosePushDevices :exec
-- None of them takes anything any more that is signed with another key.
UPDATE push_devices SET gone = true, enabled = false, revision = revision + 1 WHERE NOT gone;

-- name: TestPushDevice :execrows
UPDATE push_devices SET tested_at = @now WHERE id = @id AND (tested_at IS NULL OR tested_at <= @before);

-- name: RecordPushResult :exec
-- Of the subscription that it was sent to, and not of one that has taken its place.
UPDATE push_devices SET last_result = @result, gone = gone OR @gone::boolean, enabled = enabled AND NOT @gone::boolean,
    revision = revision + CASE WHEN @gone::boolean THEN 1 ELSE 0 END
WHERE id = @id AND revision = @revision;

-- name: PushReceives :one
-- Whether any device receives notifications now.
SELECT EXISTS (SELECT 1 FROM push_devices d WHERE d.enabled AND push_reaches(d.id, @now));

-- name: QueuePushes :execrows
-- For every device that receives them, but for those on which a page can be seen now.
INSERT INTO pushes (device_id, event_id, agent_id, created_at, due_at, expires_at)
SELECT d.id, e.id, @agent_id, @now, @due_at, @expires_at
FROM push_devices d, events e
WHERE e.id = ANY(@events::bigint[]) AND d.enabled AND push_reaches(d.id, @now) AND NOT d.session = ANY(@showing::bytea[]);

-- name: CancelPushes :exec
DELETE FROM pushes WHERE device_id = @device_id AND state <> 'over';

-- name: WithdrawPushes :exec
-- What was said before the user was last at a page is not told of any more, though they
-- have left again; nor is what has waited too long.
DELETE FROM pushes
WHERE state = 'waiting' AND (created_at <= @present_at OR expires_at <= @now) OR state = 'over' AND expires_at <= @now;

-- name: WithdrawPushesOf :exec
-- The same for the devices of a login on which a page could be seen.
DELETE FROM pushes p USING push_devices d
WHERE d.id = p.device_id AND d.session = @session::bytea AND p.state = 'waiting' AND p.created_at <= @shown_at;

-- name: LeavePushes :exec
-- A core was killed while it sent these, or could not write down what came of it. They
-- may have arrived.
UPDATE pushes SET state = 'over' WHERE state = 'sending';

-- name: NextPush :one
SELECT device_id, agent_id, due_at FROM pushes WHERE state = 'waiting' ORDER BY due_at, event_id LIMIT 1;

-- name: ClaimPushes :one
-- All that waits for a device of an agent goes together, but nothing that the push
-- service has asked to be left for later.
WITH claimed AS (
    UPDATE pushes SET state = 'sending', attempts = attempts + 1
    WHERE device_id = @device_id AND agent_id = @agent_id AND state = 'waiting' AND (attempts = 0 OR due_at <= @now)
    RETURNING event_id, attempts, expires_at
)
SELECT max(event_id)::bigint AS event_id, max(attempts)::integer AS attempts, min(expires_at)::timestamptz AS expires_at FROM claimed;

-- name: PushToSend :one
-- What was claimed, if it is still to go. unread is how much the user has not read of all
-- that agents said in their main conversations, but for those they have parted from.
SELECT sqlc.embed(d), p.name AS agent_name, a.handle, (
    SELECT count(*) FROM agents o
    JOIN members r ON r.conversation_id = o.main_conversation_id AND r.person_id = you.id
    JOIN events n ON n.conversation_id = r.conversation_id AND n.id > COALESCE(r.read_event_id, 0) AND n.kind = 'message' AND n.author_id IS DISTINCT FROM r.id
    WHERE o.goodbye_at IS NULL OR o.dormant_since IS NULL) AS unread
FROM push_devices d, agents a
JOIN persons p ON p.id = a.person_id
JOIN persons you ON you.kind = 'user'
JOIN members u ON u.conversation_id = a.main_conversation_id AND u.person_id = you.id
WHERE d.id = @device_id AND d.enabled AND push_reaches(d.id, @now)
  AND a.person_id = @agent_id AND (a.goodbye_at IS NULL OR a.dormant_since IS NULL)
  AND COALESCE(u.read_event_id, 0) < @event_id::bigint
  AND EXISTS (SELECT 1 FROM pushes q WHERE q.device_id = d.id AND q.event_id = @event_id::bigint AND q.state = 'sending');

-- name: EndPushes :exec
UPDATE pushes SET state = @state, due_at = @due_at WHERE device_id = @device_id AND agent_id = @agent_id AND state = 'sending';
