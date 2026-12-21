-- 017: 全局策略单一事实源。
-- 单例行由 id=true 的 CHECK 约束保证；默认值在首次迁移时播种。
CREATE TABLE IF NOT EXISTS system_settings (
  id BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
  default_account_type TEXT NOT NULL DEFAULT 'long'
    CHECK (default_account_type IN ('long', 'temp')),
  temp_account_default_days INTEGER NOT NULL DEFAULT 7
    CHECK (temp_account_default_days BETWEEN 1 AND 3650),
  device_limit_per_user INTEGER NOT NULL DEFAULT 3
    CHECK (device_limit_per_user BETWEEN 1 AND 100),
  password_min_length INTEGER NOT NULL DEFAULT 6
    CHECK (password_min_length BETWEEN 6 AND 128),
  cert_expiry_warn_days JSONB NOT NULL DEFAULT '[30,14,7,1]'::jsonb,
  session_idle_minutes INTEGER NOT NULL DEFAULT 30
    CHECK (session_idle_minutes BETWEEN 1 AND 1440),
  session_absolute_minutes INTEGER NOT NULL DEFAULT 720
    CHECK (session_absolute_minutes BETWEEN 1 AND 14400),
  login_limit INTEGER NOT NULL DEFAULT 5
    CHECK (login_limit BETWEEN 1 AND 100),
  login_lock_minutes INTEGER NOT NULL DEFAULT 15
    CHECK (login_lock_minutes BETWEEN 1 AND 1440),
  audit_retention_days INTEGER NOT NULL DEFAULT 180
    CHECK (audit_retention_days = 0 OR audit_retention_days BETWEEN 1 AND 3650),
  connection_retention_days INTEGER NOT NULL DEFAULT 90
    CHECK (connection_retention_days = 0 OR connection_retention_days BETWEEN 1 AND 3650),
  backup_retention_days INTEGER NOT NULL DEFAULT 30
    CHECK (backup_retention_days = 0 OR backup_retention_days BETWEEN 1 AND 3650),
  rpo_target TEXT NOT NULL DEFAULT '',
  rto_target TEXT NOT NULL DEFAULT '',
  updated_by UUID REFERENCES users(id),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (jsonb_typeof(cert_expiry_warn_days) = 'array'),
  CHECK (jsonb_array_length(cert_expiry_warn_days) BETWEEN 1 AND 20)
);

INSERT INTO system_settings (id) VALUES (true)
ON CONFLICT (id) DO NOTHING;
