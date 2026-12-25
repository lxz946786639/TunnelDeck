-- 034: 移除 RPO / RTO 目标说明字段（仅保存展示、无执行逻辑，已决定下线）。
ALTER TABLE system_settings
  DROP COLUMN IF EXISTS rpo_target,
  DROP COLUMN IF EXISTS rto_target;
