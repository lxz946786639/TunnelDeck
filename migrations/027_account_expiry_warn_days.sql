ALTER TABLE system_settings
  ADD COLUMN account_expiry_warn_days INTEGER NOT NULL DEFAULT 3
    CHECK (account_expiry_warn_days BETWEEN 1 AND 3650);
