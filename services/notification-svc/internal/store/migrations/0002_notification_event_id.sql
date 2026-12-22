-- Dedup column for NATS at-least-once delivery: when the broker
-- redelivers a message (consumer crashed before Ack, network blip),
-- the new INSERT lands on the partial unique index and is
-- short-circuited by ON CONFLICT DO NOTHING. Old rows (predating
-- this column) stay NULL and are intentionally NOT covered by the
-- index — we don't have an event_id to backfill them with, and
-- there's no operational value in retroactively deduping history.
ALTER TABLE notification_log
    ADD COLUMN IF NOT EXISTS event_id UUID;

CREATE UNIQUE INDEX IF NOT EXISTS notification_log_event_channel_idx
    ON notification_log (event_id, channel)
    WHERE event_id IS NOT NULL;
