-- 031: Quick temporary certificate issuance without approval.
ALTER TABLE certificates
  ADD COLUMN IF NOT EXISTS certificate_type TEXT NOT NULL DEFAULT 'normal'
    CHECK (certificate_type IN ('normal', 'temp'));
CREATE INDEX IF NOT EXISTS certificates_owner_type_state_idx
  ON certificates(user_id, certificate_type, state) WHERE deleted_at IS NULL;

ALTER TABLE certificate_requests
  ADD COLUMN IF NOT EXISTS certificate_type TEXT NOT NULL DEFAULT 'normal'
    CHECK (certificate_type IN ('normal', 'temp'));
ALTER TABLE certificate_requests DROP CONSTRAINT IF EXISTS certificate_requests_kind_check;
ALTER TABLE certificate_requests ADD CONSTRAINT certificate_requests_kind_check
  CHECK (kind IN ('new_certificate', 'reissue', 'quick_temp'));
CREATE INDEX IF NOT EXISTS certificate_requests_owner_type_state_idx
  ON certificate_requests(user_id, certificate_type, state);

ALTER TABLE routing_policy_revisions DROP CONSTRAINT IF EXISTS routing_policy_revisions_source_check;
ALTER TABLE routing_policy_revisions ADD CONSTRAINT routing_policy_revisions_source_check
  CHECK (source IN ('server_default', 'admin_custom', 'certificate_request', 'temp_cert_config'));

ALTER TABLE system_settings
  ADD COLUMN IF NOT EXISTS temp_cert_enabled BOOLEAN NOT NULL DEFAULT true,
  ADD COLUMN IF NOT EXISTS temp_cert_allowed_routes JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS temp_cert_validity_hours INTEGER NOT NULL DEFAULT 24 CHECK (temp_cert_validity_hours BETWEEN 1 AND 720),
  ADD COLUMN IF NOT EXISTS temp_cert_limit_per_user INTEGER NOT NULL DEFAULT 1 CHECK (temp_cert_limit_per_user BETWEEN 1 AND 20);
