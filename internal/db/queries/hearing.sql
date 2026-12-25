-- name: GetHearing :one
SELECT provider, model FROM hearing;

-- name: PutHearing :exec
INSERT INTO hearing (provider, model) VALUES (@provider, @model)
ON CONFLICT (singleton) DO UPDATE SET provider = excluded.provider, model = excluded.model;

-- name: NamesAround :many
-- What somebody may say where the user speaks: the topics of conversations and the
-- names of the agents in them, those of agents given by their own ids, and what
-- these call the user. The topic of a room that the user opened is the beginning of
-- what they wrote first, which goes nowhere, until somebody gives it another.
WITH there AS (
    SELECT p.name, a.user_name FROM agents a JOIN persons p ON p.id = a.person_id
    WHERE a.person_id = ANY(@ids::uuid[])
       OR EXISTS (SELECT 1 FROM members m WHERE m.person_id = a.person_id AND m.left_at IS NULL AND m.conversation_id = ANY(@ids::uuid[]))
), said AS (
    SELECT name FROM there UNION SELECT user_name FROM there UNION SELECT topic FROM conversations c
    WHERE c.id = ANY(@ids::uuid[]) AND (
        EXISTS (SELECT 1 FROM events e WHERE e.conversation_id = c.id AND e.kind = 'renamed')
        OR NOT EXISTS (
            SELECT 1 FROM events e JOIN members m ON m.id = e.author_id JOIN persons p ON p.id = m.person_id
            WHERE p.kind = 'user' AND e.id = (SELECT min(first.id) FROM events first WHERE first.conversation_id = c.id)
        )
    )
)
SELECT name::text AS name FROM said WHERE name <> '' ORDER BY name;
