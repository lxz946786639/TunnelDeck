-- Ensure a retried issuance task always resolves to its original certificate
-- record, and rename the per-user device quota with its new business meaning.
ALTER TABLE certificates ADD COLUMN creation_operation_id UUID;
CREATE UNIQUE INDEX certificates_creation_operation_idx
  ON certificates(creation_operation_id);

ALTER TABLE system_settings RENAME COLUMN device_limit_per_user TO certificate_limit_per_user;
