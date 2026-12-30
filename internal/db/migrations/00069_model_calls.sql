-- +goose Up

-- Not every call of a model beside an agent's own steps is made for one of them: what the
-- user says aloud is turned into words for the whole installation. And what the calls are
-- for is known to internal/calls, where more of it comes than a list here could keep up with.
ALTER TABLE jobs RENAME TO model_calls;
ALTER INDEX jobs_agent RENAME TO model_calls_agent;
ALTER INDEX jobs_pkey RENAME TO model_calls_pkey;
ALTER SEQUENCE jobs_id_seq RENAME TO model_calls_id_seq;
ALTER TABLE model_calls RENAME CONSTRAINT jobs_agent_id_fkey TO model_calls_agent_id_fkey;
ALTER TABLE model_calls DROP CONSTRAINT jobs_purpose_check;
ALTER TABLE model_calls ALTER COLUMN agent_id DROP NOT NULL;
