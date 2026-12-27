-- Add the "是否开放注册" switch to the global system settings page
-- (系统管理 → 全局策略 → 账号策略). Default off: the public registration
-- endpoint POST /api/v1/auth/register stays closed until an admin enables it.
ALTER TABLE system_settings
  ADD COLUMN IF NOT EXISTS registration_enabled BOOLEAN NOT NULL DEFAULT false;
