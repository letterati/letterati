-- +goose Up

-- One may also come at an interval, written as an agent writes a length of time: 1h, 30m
-- or 2d. That counts from due_at, which always is one of its times.
ALTER TABLE reminders DROP CONSTRAINT reminders_repeat_check;
ALTER TABLE reminders ADD CONSTRAINT reminders_repeat_check
    CHECK (repeat ~ '^(daily|weekdays|weekly|monthly|([0-9]+[dhms])+)?$');

-- The last minute at which it may come, without a zone, as first_at is. A day alone is
-- until its end.
ALTER TABLE reminders ALTER COLUMN until TYPE timestamp USING until + time '23:59';
