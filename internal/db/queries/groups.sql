-- name: GroupByChat :one
-- By the id that a group has, or else by the one it had before.
SELECT * FROM group_chats WHERE platform = @platform AND (chat_id = @chat_id OR was_id = @chat_id)
ORDER BY chat_id = @chat_id DESC LIMIT 1;

-- name: GroupChat :one
SELECT sqlc.embed(g), v.topic, v.recipient_id, v.created_at FROM group_chats g JOIN conversations v ON v.id = g.conversation_id WHERE g.conversation_id = @conversation_id;

-- name: AddGroupChat :exec
INSERT INTO group_chats (conversation_id, platform, platform_name, chat_id, apart) VALUES (@conversation_id, @platform, @platform_name, @chat_id, @apart);

-- name: SetGroupChat :exec
UPDATE group_chats SET platform_name = @platform_name, chat_id = @chat_id, was_id = @was_id, apart = @apart WHERE conversation_id = @conversation_id;

-- name: GroupAgent :one
SELECT * FROM group_agents WHERE conversation_id = @conversation_id AND agent_id = @agent_id;

-- name: CameIntoGroup :exec
-- Whoever brings an agent in again is who did so from then on. That it is there is known
-- also from what is said there, and then nobody did; and who did stays while it is there.
INSERT INTO group_agents (conversation_id, agent_id, present, invited_by, inviter_name, joined_at, stood_at)
VALUES (@conversation_id, @agent_id, true, @invited_by, @inviter_name, @now, @at)
ON CONFLICT (conversation_id, agent_id) DO UPDATE SET present = true, stood_at = GREATEST(group_agents.stood_at, excluded.stood_at),
    invited_by = CASE WHEN group_agents.present AND group_agents.invited_by <> '' THEN group_agents.invited_by ELSE excluded.invited_by END,
    inviter_name = CASE WHEN group_agents.present AND group_agents.invited_by <> '' THEN group_agents.inviter_name ELSE excluded.inviter_name END,
    joined_at = CASE WHEN group_agents.present THEN group_agents.joined_at ELSE excluded.joined_at END;

-- name: LeftGroup :exec
UPDATE group_agents SET present = false, stood_at = GREATEST(stood_at, @at) WHERE conversation_id = @conversation_id AND agent_id = @agent_id;

-- name: GroupsPresent :many
-- The groups an agent is in with its account on a platform.
SELECT g.conversation_id FROM group_agents a JOIN group_chats g ON g.conversation_id = a.conversation_id
WHERE a.agent_id = @agent_id AND g.platform = @platform AND a.present
ORDER BY g.conversation_id;

-- name: SetGroupAccess :exec
UPDATE group_agents SET access = @access WHERE conversation_id = @conversation_id AND agent_id = @agent_id;

-- name: GroupsToLeave :many
-- What an account is still in though the user has blocked its agent there.
SELECT g.conversation_id, g.chat_id FROM group_agents a JOIN group_chats g ON g.conversation_id = a.conversation_id
WHERE a.agent_id = @agent_id AND g.platform = @platform AND a.present AND a.access = 'blocked'
ORDER BY g.conversation_id;

-- name: SetGroupLimit :execrows
UPDATE agents SET group_limit = @wakes WHERE person_id = @agent_id;

-- name: CallMember :exec
-- What somebody from outside is called in a group now. A platform that does not tell may
-- have done so before.
UPDATE members SET called = COALESCE(NULLIF(@called::text, ''), called), handle = @handle WHERE id = @id;

-- name: ShutGroup :exec
-- Nobody hands over any more to an agent what others said in a group, nor sends what it
-- said there and is still waiting. What the user whispered to it waits for it, as does
-- what it told itself.
WITH unheard AS (
    UPDATE deliveries d SET state = 'unheard'
    FROM events e, members m
    WHERE e.id = d.event_id AND m.id = d.member_id AND d.state = 'pending' AND e.conversation_id = @conversation_id
      AND m.person_id = @agent_id::uuid AND e.kind IN ('message', 'reaction', 'edited') AND NOT e.payload ? 'whisper'
)
UPDATE im_outgoing o SET state = 'failed', reason = @reason
FROM events e, members m
WHERE e.id = o.event_id AND m.id = e.author_id AND o.state = 'waiting' AND e.conversation_id = @conversation_id AND m.person_id = @agent_id::uuid;

-- name: TakeGroupWake :exec
INSERT INTO group_wakes (conversation_id, agent_id, at) VALUES (@conversation_id, @agent_id, @at);

-- name: ForgetGroupWakes :exec
DELETE FROM group_wakes WHERE conversation_id = @conversation_id AND agent_id = @agent_id AND at <= @before;

-- name: GroupWakes :one
-- As PrivateWakes, for an agent in a group.
SELECT a.group_limit AS most, (SELECT count(*) FROM group_wakes t WHERE t.conversation_id = @conversation_id AND t.agent_id = a.person_id AND t.at > @after)::integer AS used,
    COALESCE((SELECT t.at FROM group_wakes t WHERE t.conversation_id = @conversation_id AND t.agent_id = a.person_id AND t.at > @after
        ORDER BY t.at DESC OFFSET a.group_limit - 1 LIMIT 1), '0001-01-01 00:00:00+00')::timestamptz AS last_in
FROM agents a WHERE a.person_id = @agent_id;

-- name: NoteGroupMessage :execrows
INSERT INTO group_messages (account_id, platform_id, event_id, said_at) VALUES (@account_id, @platform_id, @event_id, @said_at)
ON CONFLICT (account_id, platform_id) DO NOTHING;

-- name: EventByRequest :one
SELECT * FROM events WHERE request_id = @request_id;

-- name: GroupMessageOf :one
-- What an account calls so.
SELECT e.* FROM group_messages g JOIN events e ON e.id = g.event_id WHERE g.account_id = @account_id AND g.platform_id = @platform_id;

-- name: SameInGroup :one
-- The message that another account was given already and this one was not, where each
-- has another id for it: by who said it, when, and what. Of a voice message the words
-- that were made of it stand before what was written.
SELECT e.* FROM events e
WHERE e.conversation_id = @conversation_id::uuid AND e.kind = 'message' AND e.author_id = @author_id::uuid
  AND (e.payload->>'text' = @text::text OR e.payload->'files'->0 ? 'voice' AND right(e.payload->>'text', length(@text::text)) = @text::text)
  AND EXISTS (SELECT 1 FROM group_messages g WHERE g.event_id = e.id AND g.said_at = @said_at AND g.account_id <> @account_id::uuid)
  AND NOT EXISTS (SELECT 1 FROM group_messages g WHERE g.event_id = e.id AND g.account_id = @account_id)
ORDER BY e.id LIMIT 1;

-- name: SaidByAccount :one
-- The first thing with these words that an account of an agent's has sent to a group, and
-- that another account does not know yet.
SELECT o.event_id::bigint AS event_id FROM im_outgoing o
WHERE o.account_id = @by::uuid AND o.peer_id = @chat_id::text AND o.state = 'sent' AND o.event_id IS NOT NULL AND btrim(o.text) = btrim(@text::text) AND o.text <> ''
  AND NOT EXISTS (SELECT 1 FROM group_messages g WHERE g.event_id = o.event_id AND g.account_id = @account_id)
ORDER BY o.id LIMIT 1;

-- name: OurIMAccount :one
SELECT * FROM im_accounts WHERE platform = @platform AND account = @account;

-- name: OnGroupPlatform :one
-- As OnPlatform, in a group: by what the account calls the message or, where they all
-- have the same ids, any other one. key is how the requests begin of what is said in the
-- group by the id it has now.
SELECT id::text FROM (
    SELECT g.platform_id AS id, 0 AS rank, 0::bigint AS at FROM group_messages g JOIN im_accounts a ON a.id = g.account_id
    WHERE g.event_id = @event_id::bigint AND NOT g.lapsed AND (g.account_id = @account_id::uuid OR NOT @apart::boolean AND a.platform = @platform::text)
    UNION ALL
    SELECT substr(e.request_id, length(@key::text) + 1), 1, 0 FROM events e WHERE NOT @apart AND e.id = @event_id AND starts_with(e.request_id, @key)
    UNION ALL
    SELECT o.platform_id, 2, o.id FROM im_outgoing o JOIN im_accounts a ON a.id = o.account_id
    WHERE o.event_id = @event_id AND o.peer_id = @chat_id::text AND (o.account_id = @account_id OR NOT @apart AND a.platform = @platform)
      AND (o.state IN ('waiting', 'sending') OR o.state = 'sent' AND o.platform_id <> '')
) found ORDER BY rank, at LIMIT 1;

-- name: FromGroupPlatform :one
-- As FromPlatform, in a group, by the same ids as OnGroupPlatform.
SELECT event_id::bigint AS event_id FROM (
    SELECT g.event_id FROM group_messages g JOIN im_accounts a ON a.id = g.account_id
    WHERE g.platform_id = @id::text AND (g.account_id = @account_id::uuid OR NOT @apart::boolean AND a.platform = @platform::text)
    UNION ALL
    SELECT e.id FROM events e WHERE NOT @apart AND e.request_id = @key::text || @id
    UNION ALL
    SELECT o.event_id FROM im_outgoing o JOIN im_accounts a ON a.id = o.account_id
    WHERE o.event_id IS NOT NULL AND o.reaction IS NULL AND o.platform_id = @id AND o.platform_id <> '' AND o.peer_id = @chat_id::text
      AND (o.account_id = @account_id OR NOT @apart AND a.platform = @platform)
) found LIMIT 1;

-- name: TakeBackDelivery :execrows
-- What a member was told and has not seen, for it to be brought in another way.
DELETE FROM deliveries WHERE event_id = @event_id AND member_id = @member_id AND state = 'pending';

-- name: TrimGroup :exec
-- Of what was said in a group and no agent was ever told, the latest is kept, as much as
-- that is, and the newest of it always.
DELETE FROM events d USING (
    SELECT e.id, sum(octet_length(e.payload::text)) OVER (ORDER BY e.id DESC) AS upto, row_number() OVER (ORDER BY e.id DESC) AS nth
    FROM events e
    WHERE e.conversation_id = @conversation_id::uuid AND e.kind IN ('message', 'edited')
      AND NOT EXISTS (SELECT 1 FROM deliveries o WHERE o.event_id = e.id)
      AND NOT EXISTS (SELECT 1 FROM timeline t WHERE t.event_id = e.id)
      AND NOT EXISTS (SELECT 1 FROM im_outgoing o WHERE o.event_id = e.id)
      AND NOT EXISTS (SELECT 1 FROM files f WHERE f.event_id = e.id)
      AND NOT EXISTS (SELECT 1 FROM members m WHERE m.read_event_id = e.id)
) old
WHERE d.id = old.id AND old.nth > 1 AND old.upto > @most::bigint;

-- name: ListGroups :many
-- The groups an agent was ever brought into, or just one: those where something was said
-- last come first. unread is as in ListPrivate.
SELECT sqlc.embed(g), v.topic, v.recipient_id, COALESCE(last.occurred_at, v.created_at)::timestamptz AS last_at,
    (SELECT count(*) FROM events e JOIN members b ON b.id = e.author_id JOIN persons p ON p.id = b.person_id
     WHERE e.conversation_id = g.conversation_id AND e.id > COALESCE(u.read_event_id, 0) AND e.kind = 'message' AND p.kind <> 'user'
       AND (p.kind <> 'external' OR EXISTS (SELECT 1 FROM deliveries d WHERE d.event_id = e.id)))::integer AS unread
FROM group_chats g
JOIN conversations v ON v.id = g.conversation_id
JOIN persons you ON you.kind = 'user'
JOIN members u ON u.conversation_id = g.conversation_id AND u.person_id = you.id
LEFT JOIN LATERAL (
    SELECT e.id, e.occurred_at FROM events e WHERE e.conversation_id = g.conversation_id AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE g.conversation_id = sqlc.narg(conversation_id)
   OR EXISTS (SELECT 1 FROM group_agents a WHERE a.conversation_id = g.conversation_id AND a.agent_id = sqlc.narg(agent_id))
ORDER BY last.id DESC NULLS LAST, g.conversation_id
LIMIT @most;

-- name: AgentsInGroups :many
-- Every agent that was ever brought into some groups, in the order they came. member_id
-- is that of one that was never allowed there: there is none. by_user says that the user
-- brought it in, and noted that it keeps something about the group.
SELECT sqlc.embed(a), COALESCE(m.id, '00000000-0000-0000-0000-000000000000')::uuid AS member_id, m.problem,
    COALESCE(a.invited_by <> '' AND a.invited_by = i.peer_id, false)::boolean AS by_user,
    COALESCE((SELECT n.text <> '' FROM group_memories n WHERE n.agent_id = a.agent_id AND n.conversation_id = a.conversation_id ORDER BY n.version DESC LIMIT 1), false)::boolean AS noted,
    COALESCE((SELECT w.due_at FROM pending_wakes w JOIN agents s ON s.person_id = a.agent_id
        WHERE w.member_id = m.id AND s.dormant_since IS NULL AND s.goodbye_at IS NULL), '0001-01-01 00:00:00+00')::timestamptz AS next_at
FROM group_agents a
JOIN group_chats g ON g.conversation_id = a.conversation_id
LEFT JOIN members m ON m.conversation_id = a.conversation_id AND m.person_id = a.agent_id
LEFT JOIN im_accounts i ON i.agent_id = a.agent_id AND i.platform = g.platform
WHERE a.conversation_id = ANY(@ids::uuid[])
ORDER BY a.joined_at, a.agent_id;

-- name: FindGroups :many
-- The groups an agent's account is in, by the beginning of their id, or by the name in full.
SELECT sqlc.embed(v), a.access FROM group_agents a JOIN conversations v ON v.id = a.conversation_id
WHERE a.agent_id = @agent_id AND a.present
  AND (length(@id::text) >= 8 AND left(v.id::text, length(@id::text)) = @id::text OR @name::text <> '' AND lower(v.topic) = lower(@name::text))
ORDER BY left(v.id::text, length(@id::text)) = @id::text DESC, a.joined_at DESC
LIMIT 10;

-- name: PeopleInGroup :many
-- Whoever from outside said something in a group, in the order they first did.
SELECT m.person_id::uuid AS person_id, m.called, m.handle FROM members m JOIN persons p ON p.id = m.person_id
WHERE m.conversation_id = @conversation_id AND p.kind = 'external' ORDER BY m.joined_at, m.id;

-- name: LatestGroupMemory :one
SELECT * FROM group_memories WHERE agent_id = @agent_id AND conversation_id = @conversation_id ORDER BY version DESC LIMIT 1;

-- name: InsertGroupMemory :exec
INSERT INTO group_memories (agent_id, conversation_id, version, text, step, created_at) VALUES (@agent_id, @conversation_id, @version, @text, sqlc.narg(step), @now);

-- name: CurrentGroupMemories :many
-- What an agent keeps about each group, what was changed last first.
SELECT n.*, v.topic, g.platform_name FROM (
    SELECT DISTINCT ON (l.conversation_id) l.* FROM group_memories l WHERE l.agent_id = @agent_id ORDER BY l.conversation_id, l.version DESC
) n
JOIN group_chats g ON g.conversation_id = n.conversation_id
JOIN conversations v ON v.id = n.conversation_id
ORDER BY n.created_at DESC, n.conversation_id;

-- name: GroupMemoryVersions :many
-- The newest first.
SELECT * FROM group_memories WHERE agent_id = @agent_id AND conversation_id = @conversation_id ORDER BY version DESC;

-- name: LapseGroupMessages :exec
-- This and the rest are for a group that has another id now, and for two conversations
-- that turn out to be of one group: what is in the one moves into the other, which is
-- kept, and then the first is no more. This is what a group's messages were called under
-- the id that it had.
UPDATE group_messages g SET lapsed = true FROM events e WHERE e.id = g.event_id AND e.conversation_id = @conversation_id::uuid;

-- name: TopicInGroup :one
-- What a topic of a group is called, by the last message that told it.
SELECT (e.payload->'topic'->>'name')::text AS name FROM events e
WHERE e.conversation_id = @conversation_id::uuid AND e.kind = 'message' AND e.payload->'topic'->>'id' = @topic::text AND e.payload->'topic' ? 'name'
ORDER BY e.id DESC LIMIT 1;

-- name: LatestHeard :one
-- The message that was said last of those a member has seen in this wake and is not
-- finished with. A whisper is not said in the group.
SELECT e.* FROM deliveries d JOIN events e ON e.id = d.event_id
WHERE d.member_id = @member_id AND d.state = 'seen' AND e.kind = 'message' AND NOT e.payload ? 'whisper'
ORDER BY e.id DESC LIMIT 1;

-- name: GroupsIn :many
-- The groups that an agent's account is in, those where something was said last first.
-- by_user says that the user brought it in.
SELECT sqlc.embed(g), v.topic, a.access, COALESCE(last.occurred_at, v.created_at)::timestamptz AS last_at,
    COALESCE(a.invited_by <> '' AND a.invited_by = i.peer_id, false)::boolean AS by_user,
    COALESCE((SELECT n.text <> '' FROM group_memories n WHERE n.agent_id = a.agent_id AND n.conversation_id = a.conversation_id ORDER BY n.version DESC LIMIT 1), false)::boolean AS noted
FROM group_agents a
JOIN group_chats g ON g.conversation_id = a.conversation_id
JOIN conversations v ON v.id = a.conversation_id
LEFT JOIN im_accounts i ON i.agent_id = a.agent_id AND i.platform = g.platform
LEFT JOIN LATERAL (
    SELECT e.id, e.occurred_at FROM events e WHERE e.conversation_id = g.conversation_id AND e.kind = 'message' ORDER BY e.id DESC LIMIT 1
) last ON true
WHERE a.agent_id = @agent_id AND a.present
ORDER BY last.id DESC NULLS LAST, g.conversation_id;

-- name: PersonOnPlatform :one
SELECT person_id FROM person_accounts WHERE platform = @platform AND account = @account;

-- name: MoveMember :exec
UPDATE members SET conversation_id = @kept WHERE id = @id;

-- name: MoveEventsOf :exec
UPDATE events SET author_id = @kept::uuid WHERE author_id = @member_id::uuid;

-- name: RenameMemberIn :exec
-- What names a member in what happened in a conversation: whom a message is for, and who
-- said what it is a reply to.
UPDATE events SET payload = replace(payload::text, (@member_id::uuid)::text, (@kept::uuid)::text)::jsonb
WHERE conversation_id = @conversation_id::uuid AND position((@member_id::uuid)::text IN payload::text) > 0;

-- name: MoveDeliveries :exec
UPDATE deliveries SET member_id = @kept WHERE member_id = @member_id;

-- name: MoveContexts :exec
UPDATE contexts SET member_id = @kept, closed_at = COALESCE(closed_at, @now::timestamptz) WHERE member_id = @member_id;

-- name: MoveReminders :exec
UPDATE reminders SET member_id = @kept WHERE member_id = @member_id;

-- name: KeepRead :exec
UPDATE members m SET read_event_id = GREATEST(m.read_event_id, o.read_event_id) FROM members o WHERE m.id = @kept AND o.id = @member_id;

-- name: DropMember :exec
DELETE FROM members WHERE id = @id;

-- name: MoveEvents :exec
UPDATE events SET conversation_id = @kept::uuid WHERE conversation_id = @conversation_id::uuid;

-- name: MoveInvitations :exec
-- What tells agents of the group in their main conversations.
UPDATE events SET payload = jsonb_set(payload, '{group}', to_jsonb((@kept::uuid)::text)) WHERE kind IN ('invited', 'group') AND payload->>'group' = (@conversation_id::uuid)::text;

-- name: MoveGroupAgents :exec
-- What was decided in the conversation that stays holds.
INSERT INTO group_agents (conversation_id, agent_id, access, present, invited_by, inviter_name, joined_at, stood_at)
SELECT @kept, a.agent_id, a.access, a.present, a.invited_by, a.inviter_name, a.joined_at, a.stood_at FROM group_agents a WHERE a.conversation_id = @conversation_id
ON CONFLICT (conversation_id, agent_id) DO UPDATE SET present = group_agents.present OR excluded.present, stood_at = GREATEST(group_agents.stood_at, excluded.stood_at),
    access = COALESCE(NULLIF(group_agents.access, ''), excluded.access);

-- name: MoveGroupWakes :exec
UPDATE group_wakes SET conversation_id = @kept WHERE conversation_id = @conversation_id;

-- name: MoveGroupMemories :exec
UPDATE group_memories n SET conversation_id = @kept
WHERE n.conversation_id = @conversation_id AND NOT EXISTS (SELECT 1 FROM group_memories o WHERE o.conversation_id = @kept AND o.agent_id = n.agent_id);

-- name: DropGroupMemories :exec
DELETE FROM group_memories WHERE conversation_id = @conversation_id;

-- name: MoveWakeRules :exec
UPDATE wake_rules r SET conversation_id = @kept::uuid
WHERE r.conversation_id = @conversation_id::uuid AND NOT EXISTS (SELECT 1 FROM wake_rules o WHERE o.conversation_id = @kept AND o.agent_id = r.agent_id AND o.event = r.event AND o.speaker = r.speaker);

-- name: MoveListeners :exec
UPDATE listeners SET conversation_id = @kept::uuid WHERE conversation_id = @conversation_id::uuid;

-- name: MoveNotices :exec
UPDATE notices SET conversation_id = CASE WHEN conversation_id = @conversation_id::uuid THEN @kept::uuid ELSE conversation_id END,
    other_conversation_id = CASE WHEN other_conversation_id = @conversation_id THEN @kept ELSE other_conversation_id END
WHERE conversation_id = @conversation_id OR other_conversation_id = @conversation_id;

-- name: DropGroupAgents :exec
DELETE FROM group_agents WHERE conversation_id = @conversation_id;

-- name: DropGroupChat :exec
DELETE FROM group_chats WHERE conversation_id = @conversation_id;

-- name: DropConversation :exec
DELETE FROM conversations WHERE id = @id;

-- name: MoveOutgoing :exec
-- What waits for a group goes to the id that it has now.
UPDATE im_outgoing SET peer_id = @chat_id::text, due_at = LEAST(due_at, @now)
WHERE peer_id = @was::text AND state IN ('waiting', 'sending') AND account_id IN (SELECT id FROM im_accounts WHERE platform = @platform);

-- name: PlacesOutside :many
-- The private chats and groups with people from outside that an agent is in, or was.
SELECT DISTINCT c.id, c.topic FROM conversations c JOIN members m ON m.conversation_id = c.id
WHERE m.person_id = @agent_id::uuid AND outside(c.id) <> '';
