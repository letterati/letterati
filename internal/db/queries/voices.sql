-- name: ListVoices :many
-- Those of every agent, each agent's in their order.
SELECT v.*, (p.id IS NOT NULL)::boolean AS connected FROM agent_voices v LEFT JOIN providers p ON p.id = v.provider ORDER BY v.agent_id, v.place;

-- name: VoicesOf :many
SELECT v.*, (p.id IS NOT NULL)::boolean AS connected FROM agent_voices v LEFT JOIN providers p ON p.id = v.provider WHERE v.agent_id = @agent_id ORDER BY v.place;

-- name: ClearVoices :exec
DELETE FROM agent_voices WHERE agent_id = @agent_id;

-- name: AddVoice :exec
INSERT INTO agent_voices (agent_id, place, provider, voice, name) VALUES (@agent_id, @place, @provider, @voice, @name);
