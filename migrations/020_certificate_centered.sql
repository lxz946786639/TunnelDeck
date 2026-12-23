-- 020: Replace the device-as-container model with stable certificate assets.
-- Existing device rows become the stable certificate record; the former
-- certificates table becomes the immutable PKI issuance history.

ALTER TABLE certificates RENAME TO certificate_versions;
ALTER TABLE devices RENAME TO certificates;

ALTER TABLE certificate_versions RENAME COLUMN device_id TO certificate_id;
ALTER TABLE certificates ADD COLUMN device_description TEXT NOT NULL DEFAULT '';
ALTER TABLE routing_policy_revisions RENAME COLUMN device_id TO certificate_id;
ALTER TABLE ip_allocations RENAME COLUMN device_id TO certificate_id;
ALTER TABLE vpn_sessions RENAME COLUMN certificate_id TO certificate_version_id;
ALTER TABLE vpn_sessions RENAME COLUMN device_id TO certificate_id;
ALTER TABLE device_vpn_credentials RENAME TO certificate_vpn_credentials;
ALTER TABLE certificate_vpn_credentials RENAME COLUMN device_id TO certificate_id;
ALTER TABLE device_requests RENAME TO certificate_requests;
ALTER TABLE certificate_requests RENAME COLUMN device_id TO certificate_id;
ALTER TABLE certificate_requests RENAME COLUMN device_name TO certificate_name;

ALTER TABLE certificate_requests DROP CONSTRAINT IF EXISTS device_requests_kind_check;
UPDATE certificate_requests SET kind = 'new_certificate' WHERE kind = 'new_device';
ALTER TABLE certificate_requests ADD CONSTRAINT certificate_requests_kind_check
  CHECK (kind IN ('new_certificate', 'reissue'));

ALTER INDEX IF EXISTS certificates_device_idx RENAME TO certificate_versions_asset_idx;
ALTER INDEX IF EXISTS devices_owner_idx RENAME TO certificates_owner_idx;
ALTER INDEX IF EXISTS devices_standalone_idx RENAME TO certificates_standalone_idx;
ALTER INDEX IF EXISTS devices_deleted_at_idx RENAME TO certificates_deleted_at_idx;
ALTER INDEX IF EXISTS ip_allocations_active_device_idx RENAME TO ip_allocations_active_certificate_idx;
ALTER INDEX IF EXISTS vpn_sessions_device_time_idx RENAME TO vpn_sessions_certificate_time_idx;
ALTER INDEX IF EXISTS device_vpn_credentials_device_idx RENAME TO certificate_vpn_credentials_asset_idx;

CREATE INDEX IF NOT EXISTS certificate_versions_asset_idx ON certificate_versions(certificate_id, state);
CREATE INDEX IF NOT EXISTS certificate_requests_asset_idx ON certificate_requests(certificate_id) WHERE certificate_id IS NOT NULL;

UPDATE operations
SET input = (input - 'device_id' - 'certificate_id') || jsonb_build_object(
  'certificate_id', input->'device_id',
  'expected_version_id', input->'certificate_id'
)
WHERE input ? 'device_id';
UPDATE operations
SET input = (input - 'device') || jsonb_build_object('certificate', input->'device')
WHERE input ? 'device';
UPDATE operations SET target_type = 'certificate' WHERE target_type = 'device';
UPDATE operations SET type = 'certificate_delete' WHERE type = 'device_delete';
UPDATE alerts SET target_type = 'certificate' WHERE target_type = 'device';
UPDATE audit_events SET target_type = 'certificate' WHERE target_type = 'device';


ALTER TABLE certificate_versions DROP CONSTRAINT IF EXISTS certificates_state_check;
ALTER TABLE certificate_versions ADD CONSTRAINT certificate_versions_state_check CHECK (state IN ('pending','valid','expiring','expired','revoking','revoked','failed','superseded'));
DROP INDEX IF EXISTS certificates_valid_cn_idx;
CREATE UNIQUE INDEX certificate_versions_valid_cn_idx
  ON certificate_versions(common_name) WHERE state IN ('valid','expiring','expired');

-- The cutover retires every legacy client identity. Fresh issuance is required
-- in the new certificate-centered model; retain only revoked issuance history.
UPDATE certificate_versions SET state='revoked', revoked_at=COALESCE(revoked_at,now()), config_ready=false
  WHERE state IN ('valid','expiring','revoking');
UPDATE certificates SET state='disabled', disabled_at=COALESCE(disabled_at,now()), config_ready=false, current_cn=NULL
  WHERE state <> 'deleted';
UPDATE certificate_vpn_credentials SET enabled=false, updated_at=now();
UPDATE ip_allocations SET state='released', released_at=COALESCE(released_at,now())
  WHERE state IN ('reserved','active');
UPDATE vpn_sessions SET ended_at=COALESCE(ended_at,now()), end_reason=COALESCE(end_reason,'certificate_model_cutover')
  WHERE ended_at IS NULL;
