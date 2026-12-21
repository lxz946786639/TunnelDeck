-- 009: split the applicant password from the one-time credential delivery.
-- vpn_password_encrypted holds the password chosen by the applicant and must
-- survive approval. credential_delivery_encrypted holds the password revealed
-- once after a successful issue.
ALTER TABLE device_requests
  ADD COLUMN IF NOT EXISTS credential_delivery_encrypted TEXT NOT NULL DEFAULT '';

UPDATE device_vpn_credentials
SET password_status = 'uninitialized', initial_password_encrypted = ''
WHERE initial_password_encrypted = ''
  AND (password_status = 'initial' OR password_status = '' OR password_status IS NULL OR password_hash = '');

UPDATE device_vpn_credentials
SET password_status = 'changed'
WHERE password_hash <> ''
  AND (password_status = 'uninitialized' OR password_status = '' OR password_status IS NULL)
  AND initial_password_encrypted = '';