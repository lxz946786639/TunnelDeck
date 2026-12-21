ALTER TABLE device_requests ADD COLUMN IF NOT EXISTS credential_delivery_ready BOOLEAN NOT NULL DEFAULT false;
