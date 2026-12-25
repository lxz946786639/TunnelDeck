-- 033: Move VPN credential lockout policy from process environment into the
-- global system settings page (系统管理 → 全局策略 → 会话与安全), so the
-- values are editable at runtime like every other policy. Defaults match the
-- previous TUNNELDECK_VPN_AUTH_FAIL_LIMIT=5 / TUNNELDECK_VPN_AUTH_LOCK=15m.
ALTER TABLE system_settings
  ADD COLUMN IF NOT EXISTS vpn_auth_fail_limit INTEGER NOT NULL DEFAULT 5 CHECK (vpn_auth_fail_limit BETWEEN 1 AND 100),
  ADD COLUMN IF NOT EXISTS vpn_auth_lock_minutes INTEGER NOT NULL DEFAULT 15 CHECK (vpn_auth_lock_minutes BETWEEN 1 AND 1440);
