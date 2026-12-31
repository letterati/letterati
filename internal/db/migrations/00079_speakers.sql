-- +goose Up

-- Who says something is a part of a rule by itself, as the event and the place are, and no
-- longer one of the events: so a rule may be for the user alone in a group, or for an agent
-- in one room. It is empty when it does not matter who does, and for what nobody says.
ALTER TABLE wake_rules DROP CONSTRAINT wake_rules_agent_id_event_place_conversation_id_key;
ALTER TABLE wake_rules ADD COLUMN speaker text NOT NULL DEFAULT '' CHECK (speaker IN ('', 'user', 'guest', 'agent'));

-- What was one event for who says something and where. Such a rule for a kind of place where
-- that never happens did nothing, and one for everywhere stands behind one for that kind.
DELETE FROM wake_rules WHERE event = 'outside' AND place NOT IN ('', 'private') OR event IN ('group_mention', 'group_all') AND place NOT IN ('', 'groups');
DELETE FROM wake_rules r WHERE r.event IN ('outside', 'group_mention', 'group_all') AND r.place = '' AND r.conversation_id IS NULL
    AND EXISTS (SELECT FROM wake_rules o WHERE o.agent_id = r.agent_id AND o.event = r.event AND o.place <> '');
UPDATE wake_rules SET place = CASE event WHEN 'outside' THEN 'private' ELSE 'groups' END
WHERE event IN ('outside', 'group_mention', 'group_all') AND conversation_id IS NULL;
UPDATE wake_rules SET
    speaker = CASE event WHEN 'message' THEN 'user' WHEN 'outside' THEN 'guest' WHEN 'agent' THEN 'agent' ELSE '' END,
    event = CASE event WHEN 'group_mention' THEN 'message' WHEN 'group_all' THEN 'message_to_everyone' ELSE '' END
WHERE event IN ('message', 'outside', 'agent', 'group_mention', 'group_all');

ALTER TABLE wake_rules ALTER COLUMN speaker DROP DEFAULT,
    ADD CHECK (speaker = '' OR event IN ('', 'message', 'message_to_everyone')),
    ADD UNIQUE NULLS NOT DISTINCT (agent_id, event, speaker, place, conversation_id);
