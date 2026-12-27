-- 038: 异常流量告警设置。默认开启（基线倍数 3、下限 10 Mbps、上限 100 Mbps），
-- 管理员在 系统管理 → 全局策略 → 异常流量告警 中调整阈值或关闭。
-- 判定式：当前速率 > 基线倍数 × 证书自身基线 且 ≥ 告警下限；
-- 告警上限为可选绝对兜底（0 = 禁用），无基线时仅上限可触发。
ALTER TABLE system_settings
  ADD COLUMN IF NOT EXISTS traffic_alert_enabled BOOLEAN NOT NULL DEFAULT true,
  ADD COLUMN IF NOT EXISTS traffic_alert_baseline_multiplier DOUBLE PRECISION NOT NULL DEFAULT 3,
  ADD COLUMN IF NOT EXISTS traffic_alert_min_rate_mbps DOUBLE PRECISION NOT NULL DEFAULT 10,
  ADD COLUMN IF NOT EXISTS traffic_alert_max_rate_mbps DOUBLE PRECISION NOT NULL DEFAULT 100;

-- 7 天基线扫描按时间范围读取 traffic_samples；现有 UNIQUE(session_id, sampled_at)
-- 无法服务跨会话的时间窗查询，补独立时间索引。
CREATE INDEX IF NOT EXISTS traffic_samples_sampled_at_idx ON traffic_samples(sampled_at);
