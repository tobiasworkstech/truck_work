-- The customer confirms or disputes a completed ticket; staff resolve a
-- dispute (FEAT-30).
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS review_status TEXT NOT NULL DEFAULT 'none'
    CHECK (review_status IN ('none','confirmed','disputed','resolved'));
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS disputed_at TIMESTAMPTZ;
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS dispute_reason TEXT;
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS resolved_note TEXT;
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS resolved_outcome TEXT
    CHECK (resolved_outcome IN ('upheld','adjusted','declined'));
ALTER TABLE tickets ADD COLUMN IF NOT EXISTS resolved_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS tickets_disputed_idx ON tickets (created_at DESC, id DESC)
    WHERE review_status = 'disputed';
