-- 003: certificate issuance orchestration support.
-- The orchestration flow needs to keep the serial and fingerprint of a
-- certificate record, reference the immutable policy revision it was issued
-- under, and link the row back to the operation that created it.

ALTER TABLE certificates
  ADD COLUMN IF NOT EXISTS issued_policy_revision_id UUID REFERENCES routing_policy_revisions(id);

ALTER TABLE certificates
  ADD COLUMN IF NOT EXISTS operation_id UUID REFERENCES operations(id);

ALTER TABLE certificates
  ADD COLUMN IF NOT EXISTS config_ready BOOLEAN NOT NULL DEFAULT false;

CREATE UNIQUE INDEX IF NOT EXISTS certificates_valid_cn_idx
  ON certificates(common_name) WHERE state IN ('valid', 'expiring', 'expired');
