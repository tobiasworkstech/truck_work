CREATE TABLE IF NOT EXISTS invoices (
    id UUID PRIMARY KEY,
    customer_id UUID,
    job_id UUID,
    amount DECIMAL(12,2) NOT NULL DEFAULT 0,
    status TEXT NOT NULL DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
