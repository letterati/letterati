-- +goose Up

-- summary: what the agent wrote down before the older part of a context
-- went out of its sight.
ALTER TABLE timeline DROP CONSTRAINT timeline_kind_check;
ALTER TABLE timeline ADD CONSTRAINT timeline_kind_check
    CHECK (kind IN ('heard', 'said', 'step', 'result', 'note', 'summary'));

-- +goose Down
DELETE FROM context_items i USING timeline t
WHERE t.agent_id = i.agent_id AND t.seq = i.seq AND t.kind = 'summary';
DELETE FROM timeline WHERE kind = 'summary';
ALTER TABLE timeline DROP CONSTRAINT timeline_kind_check;
ALTER TABLE timeline ADD CONSTRAINT timeline_kind_check
    CHECK (kind IN ('heard', 'said', 'step', 'result', 'note'));
