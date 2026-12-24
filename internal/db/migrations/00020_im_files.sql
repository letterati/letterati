-- +goose Up

-- The file that a message to a platform is; none for words.
ALTER TABLE im_outgoing ADD COLUMN file_id uuid REFERENCES files;
CREATE INDEX im_outgoing_file ON im_outgoing (file_id) WHERE file_id IS NOT NULL;

-- +goose Down
-- A core from before would send them as messages without a word.
UPDATE im_outgoing SET state = 'failed', reason = 'late' WHERE file_id IS NOT NULL AND state IN ('waiting', 'sending');
ALTER TABLE im_outgoing DROP COLUMN file_id;
