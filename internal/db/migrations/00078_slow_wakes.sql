-- +goose Up

-- A rule may also have something wake an agent at intervals: how long there is at least
-- between two wakes for it, and up to how long that doubles while it goes on; NULL when it
-- stays as it is.
ALTER TABLE wake_rules DROP CONSTRAINT wake_rules_wake_check;
ALTER TABLE wake_rules
    ADD CONSTRAINT wake_rules_wake_check CHECK (wake IN ('now', 'quiet', 'slow', 'never')),
    ADD COLUMN gap_seconds integer CHECK (gap_seconds > 0),
    ADD COLUMN max_gap_seconds integer,
    ADD CHECK ((wake = 'slow') = (gap_seconds IS NOT NULL)),
    ADD CHECK (max_gap_seconds IS NULL OR gap_seconds IS NOT NULL AND max_gap_seconds > gap_seconds);

-- For what of these a member was to wake at intervals, as the event of the rule says, and
-- how long after the wake before: 0 for the first. The next interval goes by the last.
ALTER TABLE deliveries ADD COLUMN slow_for text, ADD COLUMN gap_seconds integer CHECK (gap_seconds >= 0),
    ADD CHECK ((slow_for IS NULL) = (gap_seconds IS NULL));
CREATE INDEX deliveries_slow ON deliveries (member_id, slow_for, event_id) WHERE slow_for IS NOT NULL;
