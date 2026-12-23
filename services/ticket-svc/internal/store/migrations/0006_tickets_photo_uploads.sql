-- One row per Idempotency-Key that has appended a photo, so a repeated upload
-- appends nothing.
CREATE TABLE IF NOT EXISTS ticket_photo_uploads (
    ticket_id  UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    key        UUID NOT NULL,
    object_key TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (ticket_id, key)
);
