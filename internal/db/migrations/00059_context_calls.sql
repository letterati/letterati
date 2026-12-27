-- +goose Up

-- What called a model in a context. A timeline is as long as an agent has lived, and how a
-- call used the provider's cache is judged by the one before it in the same context.
CREATE INDEX timeline_calls ON timeline (context_id, seq) WHERE kind IN ('step', 'summary');
