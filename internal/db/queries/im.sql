-- name: ListIMAccounts :many
SELECT * FROM im_accounts ORDER BY connected_at, id;

-- name: IMAccountsOf :many
-- An agent's, the one the user spoke on last first, or else was paired last.
SELECT * FROM im_accounts WHERE agent_id = @agent_id
ORDER BY (peer_id IS NOT NULL) DESC, spoke_at DESC NULLS LAST, paired_at DESC NULLS LAST, id;

-- name: PairedIMAccounts :many
-- One for each platform where the user is paired: of those of all agents one that works,
-- if there is any, and of these the one the user spoke on last, or else was paired last.
SELECT * FROM im_accounts one WHERE one.id IN (
    SELECT DISTINCT ON (platform) id FROM im_accounts WHERE peer_id IS NOT NULL
    ORDER BY platform, problem <> '', spoke_at DESC NULLS LAST, paired_at DESC, id
) ORDER BY one.spoke_at DESC NULLS LAST, one.id;

-- name: IMAccount :one
SELECT * FROM im_accounts WHERE id = @id;

-- name: WhoseIMAccount :one
-- Another agent's that has this account already.
SELECT p.name FROM im_accounts i JOIN persons p ON p.id = i.agent_id
WHERE i.platform = @platform AND i.account = @account AND i.agent_id <> @agent_id;

-- name: AddIMAccount :exec
INSERT INTO im_accounts (id, agent_id, platform, account, name, handle, credential, connected_at)
VALUES (@id, @agent_id, @platform, @account, @name, @handle, @credential, @now);

-- name: RenewIMAccount :exec
UPDATE im_accounts SET name = @name, handle = @handle, credential = @credential, problem = '', problem_detail = '', name_problem = NULL, avatar_problem = NULL WHERE id = @id;

-- name: DeleteIMAccount :exec
DELETE FROM im_accounts WHERE id = @id;

-- name: PairIMAccount :exec
UPDATE im_accounts SET peer_id = @peer_id, peer_name = @peer_name, peer_handle = @peer_handle, paired_at = @paired_at::timestamptz WHERE id = @id;

-- name: UnpairIMAccount :exec
UPDATE im_accounts SET peer_id = NULL, peer_name = '', peer_handle = '', paired_at = NULL, spoke_at = NULL WHERE id = @id;

-- name: SetIMCursor :exec
UPDATE im_accounts SET cursor = @cursor WHERE id = @id;

-- name: BeginIMCursor :exec
-- What was received meanwhile knows better.
UPDATE im_accounts SET cursor = @cursor WHERE id = @id AND cursor = '';

-- name: SetIMSpoke :exec
-- What was said earlier may come later, or once more.
UPDATE im_accounts SET spoke_at = GREATEST(spoke_at, @at::timestamptz) WHERE id = @id;

-- name: SetIMProblem :execrows
-- Of a credential that has been replaced meanwhile nobody wants to know.
UPDATE im_accounts SET problem = @problem, problem_detail = @detail
WHERE id = @id AND credential = @credential AND (problem, problem_detail) IS DISTINCT FROM (@problem::text, @detail::text);

-- name: IMAccountName :one
-- What an account is called, and what it is to be called.
SELECT i.name, i.name_problem, p.name AS agent FROM im_accounts i JOIN persons p ON p.id = i.agent_id WHERE i.id = @id;

-- name: SetIMName :execrows
UPDATE im_accounts SET name = @name, name_problem = NULL WHERE id = @id AND credential = @credential;

-- name: SetIMNameProblem :execrows
UPDATE im_accounts SET name_problem = @problem::text
WHERE id = @id AND credential = @credential AND name_problem IS DISTINCT FROM @problem::text;

-- name: IMAccountAvatar :one
-- The avatar an account was given last, and the one it is to have, which is none while
-- its agent has none.
SELECT i.avatar_file_id AS given, i.avatar_problem, v.file_id AS agent
FROM im_accounts i
LEFT JOIN avatars v ON v.person_id = i.agent_id AND v.version = (SELECT max(l.version) FROM avatars l WHERE l.person_id = i.agent_id)
WHERE i.id = @id;

-- name: SetIMAvatar :execrows
UPDATE im_accounts SET avatar_file_id = @avatar_file_id, avatar_problem = NULL WHERE id = @id AND credential = @credential;

-- name: SetIMAvatarProblem :execrows
UPDATE im_accounts SET avatar_problem = @problem::text
WHERE id = @id AND credential = @credential AND avatar_problem IS DISTINCT FROM @problem::text;

-- name: AddIMPairingLink :exec
-- The ones before it do not work any more.
WITH old AS (UPDATE im_pairing_links SET expires_at = @now WHERE account_id = @account_id AND used_at IS NULL AND expires_at > @now)
INSERT INTO im_pairing_links (secret_hash, account_id, expires_at) VALUES (@secret_hash, @account_id, @expires_at);

-- name: GetIMPairingLink :one
SELECT * FROM im_pairing_links WHERE secret_hash = @secret_hash AND account_id = @account_id;

-- name: UseIMPairingLink :exec
UPDATE im_pairing_links SET used_at = @now::timestamptz WHERE secret_hash = @secret_hash;

-- name: UserSpokeFrom :one
-- Where the latest came from that the user said, among what an agent has seen in
-- this wake and not finished with. To have it go on after a pause, to say goodbye
-- and to meet it again are as good as a word, and are done on the web, whatever they
-- wrote elsewhere before.
SELECT COALESCE(e.payload #>> '{via,platform}', '')::text AS platform, COALESCE(e.payload #>> '{via,name}', '')::text AS name
FROM deliveries d
JOIN events e ON e.id = d.event_id
JOIN members m ON m.id = e.author_id
JOIN persons p ON p.id = m.person_id
WHERE d.member_id = @member_id AND d.state = 'seen' AND e.kind IN ('letter', 'message', 'resumed', 'goodbye', 'met') AND p.kind = 'user'
ORDER BY e.id DESC
LIMIT 1;

-- name: AddOutgoing :one
-- It returns 0 for what was written down before.
WITH added AS (
    INSERT INTO im_outgoing (account_id, event_id, key, peer_id, topic, text, file_id, reply_to, needs_id, reaction, created_at, due_at)
    VALUES (@account_id::uuid, sqlc.narg(event_id), @key, sqlc.narg(peer_id), @topic, @text, sqlc.narg(file_id), sqlc.narg(reply_to), sqlc.narg(needs_id), sqlc.narg(reaction), @now, @now)
    ON CONFLICT (key) DO NOTHING
    RETURNING id
)
SELECT COALESCE((SELECT id FROM added), 0)::bigint;

-- name: OnPlatform :one
-- The id by which a platform knows a message of a conversation, for a reply through an
-- account: what was said there to it, or what it sent, of which the first part stands for
-- all. It is empty when that is still to be sent, and there is no row when the message is
-- not there. key is how the requests of what is said to the account begin.
SELECT id::text FROM (
    SELECT substr(e.request_id, length(@key::text) + 1) AS id, 0 AS at FROM events e WHERE e.id = @event_id::bigint AND starts_with(e.request_id, @key)
    UNION ALL
    SELECT o.platform_id, o.id FROM im_outgoing o
    WHERE o.event_id = @event_id AND o.account_id = @account_id::uuid AND (o.state IN ('waiting', 'sending') OR o.state = 'sent' AND o.platform_id <> '')
) found ORDER BY at LIMIT 1;

-- name: FromPlatform :one
-- The message that a platform knows by an id: with an event when it is one of the
-- conversation, and without one when Letterati itself said the text there. key is as in
-- OnPlatform.
SELECT event_id::bigint AS event_id, text::text AS text FROM (
    SELECT e.id AS event_id, '' AS text FROM events e WHERE e.request_id = @key::text || @id::text
    UNION ALL
    SELECT COALESCE(CASE WHEN o.key NOT LIKE '%:files' THEN o.event_id END, 0), o.text FROM im_outgoing o WHERE o.account_id = @account_id::uuid AND o.reaction IS NULL AND o.platform_id = @id AND o.platform_id <> ''
) found LIMIT 1;

-- name: KnownOnPlatform :one
-- The message in any conversation that a platform knows by an id through an account, for
-- one that tells only that: what was said to the account alone, what the account was given
-- in a group, or what it sent. key is as in OnPlatform.
SELECT event_id::bigint AS event_id FROM (
    SELECT e.id AS event_id FROM events e WHERE e.request_id = @key::text || @id::text
    UNION ALL
    SELECT g.event_id FROM group_messages g WHERE g.account_id = @account_id::uuid AND g.platform_id = @id
    UNION ALL
    SELECT o.event_id FROM im_outgoing o
    WHERE o.account_id = @account_id AND o.reaction IS NULL AND o.platform_id = @id AND o.platform_id <> '' AND o.event_id IS NOT NULL AND o.key NOT LIKE '%:files'
) found LIMIT 1;

-- name: BesideReaction :one
-- What there is to know before a reaction of an account's is sent: whether another one
-- waits behind it that takes its place, and what the platform calls the one that the account
-- put on the same message before.
SELECT EXISTS (SELECT 1 FROM im_outgoing l WHERE l.account_id = o.account_id AND l.reply_to = o.reply_to AND l.reaction IS NOT NULL AND l.id > o.id AND l.state = 'waiting') AS replaced,
    COALESCE((SELECT b.platform_id FROM im_outgoing b
        WHERE b.account_id = o.account_id AND b.reply_to = o.reply_to AND b.reaction IS NOT NULL AND b.id < o.id AND b.state = 'sent' ORDER BY b.id DESC LIMIT 1), '')::text AS had
FROM im_outgoing o WHERE o.id = @id;

-- name: LeaveNeeding :execrows
-- What was to follow a reply that was refused is not sent.
UPDATE im_outgoing SET state = 'failed', reason = @reason WHERE needs_id = @id::bigint AND state = 'waiting';

-- name: HeardOnIM :one
-- Whether a message was taken in before, or the user was told why it was not.
SELECT (EXISTS (SELECT FROM events WHERE request_id = @key) OR EXISTS (SELECT FROM im_outgoing WHERE key = @key))::boolean AS heard;

-- name: NextOutgoing :one
-- What an account sends next. To whomever it writes, a person or a group, the ones behind
-- it wait for it, but no other of them does: a group may take little at once. What a core
-- was sending when it was killed comes before all. grouped says that it is to a group.
SELECT sqlc.embed(o), (outside(e.conversation_id) = 'group')::boolean AS grouped
FROM im_outgoing o JOIN im_accounts a ON a.id = o.account_id LEFT JOIN events e ON e.id = o.event_id
WHERE o.account_id = @account_id::uuid AND o.state IN ('waiting', 'sending') AND NOT EXISTS (
    SELECT 1 FROM im_outgoing b WHERE b.account_id = o.account_id AND b.state IN ('waiting', 'sending') AND b.id < o.id
      AND COALESCE(b.peer_id, a.peer_id) IS NOT DISTINCT FROM COALESCE(o.peer_id, a.peer_id))
ORDER BY o.state <> 'sending', o.due_at, o.id LIMIT 1;

-- name: BeginOutgoing :one
-- It returns whom it is to; nothing when it is not to be sent any more.
UPDATE im_outgoing o SET state = 'sending', tries = tries + 1, asked_at = COALESCE(asked_at, @now::timestamptz)
FROM im_accounts a
WHERE o.id = @id AND o.state = 'waiting' AND a.id = o.account_id
RETURNING COALESCE(o.peer_id, a.peer_id, '')::text AS peer;

-- name: PutOffOutgoing :exec
-- asked_at stays only when the platform may have taken it.
UPDATE im_outgoing SET state = 'waiting', due_at = @due_at, asked_at = CASE WHEN @maybe::boolean THEN asked_at END WHERE id = @id;

-- name: EndOutgoing :exec
UPDATE im_outgoing SET state = @state, reason = @reason, detail = @detail, platform_id = @platform_id WHERE id = @id;

-- name: DropOutgoing :one
-- What an agent said and an account has not sent yet stays unsent. It returns
-- how many messages to the user that are, without the reactions.
WITH dropped AS (
    UPDATE im_outgoing SET state = 'failed', reason = @reason WHERE account_id = @account_id::uuid AND state = 'waiting' AND event_id IS NOT NULL
    RETURNING event_id, peer_id, reaction
)
SELECT count(DISTINCT event_id)::integer FROM dropped WHERE peer_id IS NULL AND reaction IS NULL;

-- name: NotArrived :many
-- What agents said in a conversation and is not, or not all, where it was sent
-- to: once for the words of each message, by the first part that failed or else
-- one that is still to be sent, and once for each of its files. A reaction that did not
-- arrive is not on the message (ReactionsOn), and that is all there is to show of it.
SELECT * FROM (
    SELECT DISTINCT ON (o.event_id, o.file_id) o.id, o.event_id, o.reason, o.detail, CASE WHEN v.said THEN '' ELSE COALESCE(f.name, '') END::text AS file, v.said AS aloud
    FROM im_outgoing o JOIN events e ON e.id = o.event_id LEFT JOIN files f ON f.id = o.file_id
        CROSS JOIN LATERAL (SELECT COALESCE(o.file_id IS NOT NULL AND e.payload->'files'->0->>'voice' = 'said', false)::boolean AS said) v
    WHERE e.conversation_id = @conversation_id AND o.state <> 'sent' AND o.reaction IS NULL
    ORDER BY o.event_id, o.file_id, (o.state = 'failed') DESC, o.id
) one
ORDER BY one.event_id DESC, one.id
LIMIT 1000;

-- name: AgentOnIM :one
SELECT p.name, a.language, (a.awake_at IS NOT NULL)::boolean AS awake, a.dormant_since, a.goodbye_at FROM agents a JOIN persons p ON p.id = a.person_id WHERE a.person_id = @agent_id;

-- name: HurryOutgoing :exec
-- What an account could not send it can again.
UPDATE im_outgoing SET due_at = LEAST(due_at, @now) WHERE account_id = @account_id::uuid AND state = 'waiting';

-- name: ForsakenOutgoing :exec
-- What a core was sending when it was killed, for an account that is gone.
UPDATE im_outgoing SET state = 'failed', reason = @reason WHERE state = 'sending' AND account_id IS NULL;

-- name: IMPlatformOf :one
SELECT im_platform FROM agents WHERE person_id = @agent_id;

-- name: ChooseIMPlatform :execrows
-- One where nobody is paired cannot be chosen; empty chooses none.
UPDATE agents SET im_platform = @platform WHERE person_id = @agent_id
  AND (@platform::text = '' OR EXISTS (SELECT FROM im_accounts i WHERE i.agent_id = @agent_id AND i.platform = @platform AND i.peer_id IS NOT NULL));

-- name: MainConversation :one
SELECT main_conversation_id FROM agents WHERE person_id = @agent_id;

-- name: SetHearsGroups :execrows
UPDATE im_accounts SET hears_groups = @hears::boolean WHERE id = @id AND credential = @credential AND hears_groups IS DISTINCT FROM @hears::boolean;

-- name: KnowStickerFile :exec
-- What an account calls a file from now on.
INSERT INTO im_sticker_files (account_id, sha256, platform_id)
SELECT @account_id::uuid, f.sha256, @platform_id FROM files f WHERE f.id = @file_id AND EXISTS (SELECT FROM im_accounts a WHERE a.id = @account_id)
ON CONFLICT (account_id, sha256) DO UPDATE SET platform_id = excluded.platform_id;

-- name: StickerFile :one
SELECT k.platform_id FROM im_sticker_files k JOIN files f ON f.sha256 = k.sha256 WHERE k.account_id = @account_id AND f.id = @file_id;

-- name: CustomEmoji :many
SELECT c.emoji_id, c.is_of, sqlc.embed(f) FROM custom_emoji c JOIN files f ON f.id = c.file_id WHERE c.platform = @platform AND c.emoji_id = ANY(@ids::text[]);

-- name: KeepCustomEmoji :execrows
INSERT INTO custom_emoji (platform, emoji_id, file_id, is_of) VALUES (@platform, @emoji_id, @file_id, @is_of) ON CONFLICT DO NOTHING;

-- name: PayloadOf :one
SELECT payload FROM events WHERE id = @id;
