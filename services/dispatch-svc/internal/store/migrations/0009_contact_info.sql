-- Channel-native contact addresses, keyed by JWT sub (== customers.id /
-- drivers.id). Kept separate from the customers/drivers rows so the
-- registry queries stay untouched and the data has one owner: onboarding
-- writes it, the internal contacts endpoint reads it, notification-svc
-- resolves recipients through that endpoint.
CREATE TABLE IF NOT EXISTS contact_info (
    sub        UUID PRIMARY KEY,
    email      TEXT,
    phone      TEXT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Dev personas (same fixed UUIDs as the Keycloak realm export and the
-- rebuild.sh seed) so the local notification flow resolves real-looking
-- addresses out of the box — Mailpit catches the domain locally.
INSERT INTO contact_info (sub, email, phone) VALUES
    ('44444444-4444-4444-4444-444444444444', 'alice@truckwork.local', '+15550100001'),
    ('22222222-2222-2222-2222-222222222222', 'bob@truckwork.local',   '+15550100002'),
    ('55555555-5555-5555-5555-555555555555', 'joe@truckwork.local',   '+15550100003'),
    ('77777777-7777-7777-7777-777777777777', 'peter@truckwork.local', '+15550100004'),
    ('11111111-1111-1111-1111-111111111111', 'carol@truckwork.local', '+15550100005')
ON CONFLICT (sub) DO NOTHING;
