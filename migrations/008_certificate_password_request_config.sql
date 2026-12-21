-- 008: certificate issuance password and request configuration refactor.
--
-- Device VPN credentials retain a safely decryptable initial password only
-- while it remains untouched. Once the password is changed or reset the
-- ciphertext is cleared and the credential is marked changed. Password
-- authentication is mandatory for every issued device certificate.

ALTER TABLE device_vpn_credentials
  ADD COLUMN IF NOT EXISTS initial_password_encrypted TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS initial_password_source TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS password_status TEXT NOT NULL DEFAULT 'uninitialized',
  ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ;

UPDATE device_vpn_credentials
SET password_status = 'uninitialized'
WHERE password_status = '' OR password_status IS NULL;

ALTER TABLE device_requests
  ADD COLUMN IF NOT EXISTS validity_days INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS fixed_ip TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS policy JSONB NOT NULL DEFAULT '{}'::jsonb,
  ADD COLUMN IF NOT EXISTS vpn_credential_mode TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS vpn_password_encrypted TEXT NOT NULL DEFAULT '';

ALTER TABLE device_requests DROP COLUMN IF EXISTS vpn_password_plain;

CREATE INDEX IF NOT EXISTS device_vpn_credentials_password_status_idx
  ON device_vpn_credentials(password_status);
