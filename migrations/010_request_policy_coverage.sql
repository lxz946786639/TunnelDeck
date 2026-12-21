-- 010: keep the applicant's original access requirements separate from the
-- administrator-approved final configuration. Coverage exceptions are
-- administrator-only and must be recorded in the audit log.
ALTER TABLE device_requests
  ADD COLUMN IF NOT EXISTS requested_route_cidrs JSONB NOT NULL DEFAULT '[]'::jsonb,
  ADD COLUMN IF NOT EXISTS requested_fixed_ip TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS coverage_exception_note TEXT NOT NULL DEFAULT '';