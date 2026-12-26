-- 036: 客户端接入可用性监控。
-- endpoint_monitor_settings 为单例行（id 恒为 TRUE），保存管理员在「客户端接入」
-- 页面配置的监控开关、探测间隔与统计窗口；endpoint_checks 保存每次探测结果，
-- 供可用性百分比与近 60 次记录条展示。手动「测试连通性」为即时结果、不落库，
-- 因此本表只记录监控 worker 的探测。
CREATE TABLE IF NOT EXISTS endpoint_monitor_settings (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  enabled BOOLEAN NOT NULL DEFAULT FALSE,
  interval_seconds INTEGER NOT NULL DEFAULT 60 CHECK (interval_seconds BETWEEN 30 AND 3600),
  window_days INTEGER NOT NULL DEFAULT 7 CHECK (window_days BETWEEN 1 AND 30),
  updated_by UUID REFERENCES users(id),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS endpoint_checks (
  id BIGSERIAL PRIMARY KEY,
  checked_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  ok BOOLEAN NOT NULL,
  latency_ms INTEGER,
  error TEXT
);

CREATE INDEX IF NOT EXISTS endpoint_checks_checked_at_idx ON endpoint_checks (checked_at DESC);

INSERT INTO endpoint_monitor_settings (id) VALUES (TRUE) ON CONFLICT (id) DO NOTHING;
