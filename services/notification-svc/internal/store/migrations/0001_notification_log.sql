CREATE TABLE IF NOT EXISTS notification_log (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    channel      TEXT NOT NULL,
    recipient_id TEXT NOT NULL,
    subject      TEXT NOT NULL,
    body         TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'sent',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS notification_log_recipient_idx ON notification_log (recipient_id, created_at DESC);
CREATE INDEX IF NOT EXISTS notification_log_channel_idx   ON notification_log (channel, created_at DESC);
