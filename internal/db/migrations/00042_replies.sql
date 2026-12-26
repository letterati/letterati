-- +goose Up

-- reply_to is the message that this one is sent as a reply to. What an agent said at once
-- with it, or the rest of a long text, needs it: whoever reads that without the reply
-- before it does not know what it is about, so when the reply is refused, neither is that
-- sent.
ALTER TABLE im_outgoing ADD COLUMN reply_to bigint REFERENCES events ON DELETE CASCADE;
ALTER TABLE im_outgoing ADD COLUMN needs_id bigint REFERENCES im_outgoing ON DELETE CASCADE;
CREATE INDEX im_outgoing_needs ON im_outgoing (needs_id) WHERE needs_id IS NOT NULL;

-- Which message somebody replies to is found by the platform's id for it. For Telegram
-- that has to say in which chat it is, as it does for what comes in.
UPDATE im_outgoing o SET platform_id = COALESCE(o.peer_id, a.peer_id) || ':' || o.platform_id
FROM im_accounts a
WHERE a.id = o.account_id AND a.platform = 'telegram' AND o.platform_id <> '' AND COALESCE(o.peer_id, a.peer_id) IS NOT NULL;
CREATE INDEX im_outgoing_platform ON im_outgoing (account_id, platform_id) WHERE platform_id <> '';

-- +goose Down
DROP INDEX im_outgoing_platform;
UPDATE im_outgoing SET platform_id = split_part(platform_id, ':', 2) WHERE platform_id LIKE '%:%';
ALTER TABLE im_outgoing DROP COLUMN needs_id;
ALTER TABLE im_outgoing DROP COLUMN reply_to;
