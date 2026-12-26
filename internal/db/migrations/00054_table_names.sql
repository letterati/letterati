-- +goose Up

-- Names that say what is in a table, for whoever reads the database without the code
-- beside it. Nothing but names changes, and the rows stay.
--
-- No function, view or trigger names one of these tables or columns. Postgres keeps
-- the body of a function as text, and would not have changed it along with them.

ALTER TABLE wakes RENAME TO pending_wakes;
ALTER TABLE im_links RENAME TO im_pairing_links;
ALTER TABLE leaving_containers RENAME TO container_cleanups;
ALTER TABLE leaving_workspaces RENAME TO workspace_cleanups;
ALTER TABLE model_lengths RENAME TO provider_models;
ALTER TABLE provider_models RENAME COLUMN listed TO listed_context_length;
ALTER TABLE provider_models RENAME COLUMN said TO custom_context_length;
ALTER TABLE skill_states RENAME TO skill_syncs;
ALTER TABLE space_processes RENAME TO space_commands;
ALTER TABLE private_notes RENAME TO person_memories;

ALTER INDEX im_links_account RENAME TO im_pairing_links_account;
ALTER INDEX space_processes_agent RENAME TO space_commands_agent;

-- The constraints are named after their tables, and the indexes of the primary keys
-- follow them. They are looked up and not listed, since before version 18 Postgres has
-- none for NOT NULL, and to rename one that is not there would fail.
-- +goose StatementBegin
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT o.conrelid::regclass AS renamed, o.conname AS was,
            n.name || CASE substr(o.conname, length(n.was) + 1)
                WHEN '_listed_not_null' THEN '_listed_context_length_not_null'
                WHEN '_said_not_null' THEN '_custom_context_length_not_null'
                ELSE substr(o.conname, length(n.was) + 1)
            END AS name
        FROM (VALUES
            ('wakes', 'pending_wakes'),
            ('im_links', 'im_pairing_links'),
            ('leaving_containers', 'container_cleanups'),
            ('leaving_workspaces', 'workspace_cleanups'),
            ('model_lengths', 'provider_models'),
            ('skill_states', 'skill_syncs'),
            ('space_processes', 'space_commands'),
            ('private_notes', 'person_memories')
        ) AS n (was, name)
        JOIN pg_constraint o ON o.conrelid = n.name::regclass AND starts_with(o.conname, n.was || '_')
    LOOP
        EXECUTE format('ALTER TABLE %s RENAME CONSTRAINT %I TO %I', c.renamed, c.was, c.name);
    END LOOP;
END
$$;
-- +goose StatementEnd
