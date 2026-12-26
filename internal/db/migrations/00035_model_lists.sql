-- +goose Up

-- Which models serve which use, such as 'chat', in the order in which they are
-- taken: a list for each use, and in its place another one for an agent that has its
-- own. What is said goes to the providers of these models and to no other, so only
-- the user puts one here.
CREATE TABLE model_lists (
    -- Whose list it stands in; none for the default, which is that of every agent
    -- without a list of its own for the use.
    agent_id uuid    REFERENCES agents (person_id) ON DELETE CASCADE,
    usage    text    NOT NULL,
    -- From 1. At 0 there may be a row without a model: it says that there is a list,
    -- even if nothing else is in it. An empty one means something else than none does:
    -- for 'outside', private chats with others, that these go as the others do.
    -- Lists for 'chat' have no such row, since nobody can do without a model there.
    place    integer NOT NULL,
    -- It need not be connected: a model keeps its place while its provider is not, and is
    -- passed over. So this refers to no row of providers.
    provider text,
    model    text,
    CHECK ((place = 0) = (provider IS NULL)),
    CHECK ((place = 0) = (model IS NULL)),
    CHECK (place = 0 OR place > 0 AND model <> ''),
    CHECK (usage <> 'chat' OR place > 0),
    UNIQUE NULLS NOT DISTINCT (agent_id, usage, provider, model)
);

-- Until now there was one model for each use, by default and for an agent, and for
-- talking there were others behind it, again by default and for an agent. Who had only
-- one of the two for itself gets a whole list of its own, with the same models in the
-- same order as before.
INSERT INTO model_lists (agent_id, usage, place, provider, model)
WITH talks AS (
    -- Which lists there are, with whose models come behind the first.
    SELECT NULL::uuid AS agent_id, u.usage, NULL::uuid AS others FROM usages u WHERE u.usage <> 'search'
    UNION SELECT NULL, 'chat', NULL WHERE EXISTS (SELECT 1 FROM backups WHERE agent_id IS NULL)
    UNION SELECT a.person_id, o.usage, CASE WHEN a.own_backups THEN a.person_id END
        FROM agents a JOIN agent_usages o ON o.agent_id = a.person_id WHERE o.usage <> 'search'
    UNION SELECT a.person_id, u.usage, a.person_id FROM agents a, usages u WHERE a.own_backups AND u.usage <> 'search'
    UNION SELECT a.person_id, 'chat', a.person_id FROM agents a WHERE a.own_backups
), entries AS (
    SELECT t.agent_id, t.usage, -1 AS place, COALESCE(o.provider, u.provider) AS provider, COALESCE(o.model, u.model) AS model
    FROM talks t
    LEFT JOIN agent_usages o ON o.agent_id = t.agent_id AND o.usage = t.usage
    LEFT JOIN usages u ON u.usage = t.usage
    WHERE COALESCE(o.provider, u.provider) IS NOT NULL
    UNION ALL
    SELECT t.agent_id, t.usage, b.place, b.provider, b.model
    FROM talks t JOIN backups b ON b.agent_id IS NOT DISTINCT FROM t.others
), once AS (
    SELECT agent_id, usage, provider, model, min(place) AS place FROM entries GROUP BY agent_id, usage, provider, model
)
SELECT agent_id, usage, row_number() OVER (PARTITION BY agent_id, usage ORDER BY place), provider, model FROM once;

INSERT INTO model_lists (agent_id, usage, place, provider, model)
WITH searches AS (
    SELECT NULL::uuid AS agent_id, provider, model FROM usages WHERE usage = 'search'
    UNION ALL SELECT agent_id, provider, model FROM agent_usages WHERE usage = 'search'
)
SELECT agent_id, 'search', 0, NULL, NULL FROM searches
UNION ALL SELECT agent_id, 'search', 1, provider, model FROM searches;

INSERT INTO model_lists (agent_id, usage, place)
SELECT DISTINCT agent_id, 'outside', 0 FROM model_lists WHERE usage = 'outside';

-- Here the choice was kept while its provider was not connected, and still is. Only a
-- compatible one never comes back under the same id.
INSERT INTO model_lists (usage, place, provider, model)
SELECT 'hearing', 0, NULL, NULL FROM hearing
UNION ALL SELECT 'hearing', 1, provider, model FROM hearing
WHERE provider <> '' AND (provider NOT LIKE 'compatible:%' OR provider IN (SELECT id FROM providers));

DROP TABLE hearing;
DROP TABLE backups;
DROP TABLE agent_usages;
DROP TABLE usages;
ALTER TABLE agents DROP COLUMN own_backups;

-- What the user was told in a conversation: that the first model of an agent's list
-- needs them, and another one answers. It is told once, so this stays until the first
-- one answers there again.
ALTER TABLE members DROP COLUMN stand_in, ADD COLUMN replaced jsonb;

-- replaced: another model answers there in place of the first one, which needs the
-- user. Only they are told.
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge', 'replaced'));

-- +goose Down
-- As in 00015: a turn ended behind the last event before it, and what the user has
-- read stays read.
UPDATE coding_turns c SET after_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'replaced')
FROM events e WHERE e.id = c.after_event_id AND e.kind = 'replaced';
UPDATE members m SET read_event_id = (SELECT max(o.id) FROM events o WHERE o.conversation_id = e.conversation_id AND o.id < e.id AND o.kind <> 'replaced')
FROM events e WHERE e.id = m.read_event_id AND e.kind = 'replaced';
DELETE FROM events WHERE kind = 'replaced';
ALTER TABLE events DROP CONSTRAINT events_kind_check;
ALTER TABLE events ADD CONSTRAINT events_kind_check
    CHECK (kind IN ('letter', 'message', 'nap', 'joined', 'removed', 'renamed', 'stopped', 'pass', 'command', 'turn', 'reminder', 'daily', 'im', 'rebuilt', 'named', 'changed', 'paused', 'resumed', 'goodbye', 'parted', 'met', 'access', 'nudge'));

ALTER TABLE members DROP COLUMN replaced, ADD COLUMN stand_in jsonb;
ALTER TABLE agents ADD COLUMN own_backups boolean NOT NULL DEFAULT false;
CREATE TABLE usages (
    usage    text PRIMARY KEY,
    provider text NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text NOT NULL
);
CREATE TABLE agent_usages (
    agent_id uuid NOT NULL REFERENCES agents (person_id) ON DELETE CASCADE,
    usage    text NOT NULL,
    provider text NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text NOT NULL,
    PRIMARY KEY (agent_id, usage)
);
CREATE TABLE backups (
    agent_id uuid    REFERENCES agents (person_id) ON DELETE CASCADE,
    place    integer NOT NULL,
    provider text    NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    model    text    NOT NULL,
    UNIQUE NULLS NOT DISTINCT (agent_id, provider, model)
);
CREATE TABLE hearing (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    provider  text    NOT NULL,
    model     text    NOT NULL,
    CHECK ((provider = '') = (model = ''))
);

-- The first of each list is the one model there was for a use. What stands behind it
-- is only known for 'chat', and what is not connected only for 'hearing'.
CREATE TEMPORARY TABLE places ON COMMIT DROP AS
    SELECT l.agent_id, l.usage, l.provider, l.model, row_number() OVER (PARTITION BY l.agent_id, l.usage ORDER BY p.id IS NULL, l.place) AS place
    FROM model_lists l LEFT JOIN providers p ON p.id = l.provider
    WHERE l.place > 0 AND (p.id IS NOT NULL OR l.usage = 'hearing');
INSERT INTO usages (usage, provider, model)
SELECT usage, provider, model FROM places WHERE agent_id IS NULL AND usage <> 'hearing' AND place = 1;
INSERT INTO agent_usages (agent_id, usage, provider, model)
SELECT agent_id, usage, provider, model FROM places WHERE agent_id IS NOT NULL AND place = 1;
INSERT INTO backups (agent_id, place, provider, model)
SELECT agent_id, place - 2, provider, model FROM places WHERE usage = 'chat' AND place > 1;
UPDATE agents SET own_backups = true WHERE person_id IN (SELECT agent_id FROM places WHERE usage = 'chat');
INSERT INTO hearing (provider, model)
SELECT COALESCE(p.provider, ''), COALESCE(p.model, '')
FROM model_lists l LEFT JOIN places p ON p.usage = 'hearing' AND p.place = 1
WHERE l.usage = 'hearing' AND l.place = 0;
DROP TABLE model_lists;
