CREATE TABLE IF NOT EXISTS payouts (
    id UUID PRIMARY KEY,
    driver_id UUID NOT NULL,
    job_id UUID,
    amount DECIMAL(12,2) NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
