-- +goose Up

-- The user stops whatever goes on in a conversation at that moment, and nothing
-- else: what comes afterwards wakes an agent as ever. So there is no conversation
-- that is stopped any more. An archived one still wakes nobody.
--
-- What was kept back in one until the user spoke there is seen with whatever wakes
-- the agent next, as everything is now that came before a stop.
UPDATE deliveries d SET wakes = false
FROM members m, conversations c
WHERE m.id = d.member_id AND c.id = m.conversation_id AND c.stopped_at IS NOT NULL AND d.state = 'pending' AND d.wakes;
ALTER TABLE conversations DROP COLUMN stopped_at;

-- +goose Down
ALTER TABLE conversations ADD COLUMN stopped_at timestamptz;
UPDATE conversations SET stopped_at = archived_at;
