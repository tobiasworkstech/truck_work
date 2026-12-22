INSERT INTO trucks (id, name, type, status, location, driver_id, created_at, updated_at) 
VALUES (
    '33333333-3333-3333-3333-333333333333', 
    'Volvo VNL 860', 
    'truck', 
    'available', 
    'Chicago Depot', 
    '22222222-2222-2222-2222-222222222222', 
    NOW(), 
    NOW()
) ON CONFLICT (id) DO NOTHING;
