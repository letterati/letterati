-- +goose Up
ALTER TABLE coding_agents DROP CONSTRAINT coding_agents_vendor_check;
ALTER TABLE coding_agents ADD CONSTRAINT coding_agents_vendor_check CHECK (vendor IN ('codex', 'claude', 'antigravity', 'pi'));

-- +goose Down
-- Those that are there stay, with all that was said in their rooms: a core
-- from before cannot work with them, and the way up finds them again.
ALTER TABLE coding_agents DROP CONSTRAINT coding_agents_vendor_check;
ALTER TABLE coding_agents ADD CONSTRAINT coding_agents_vendor_check CHECK (vendor IN ('codex', 'claude', 'antigravity')) NOT VALID;
