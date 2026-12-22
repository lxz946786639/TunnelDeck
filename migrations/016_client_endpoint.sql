-- 016_client_endpoint.sql
-- 客户端连接地址（.ovpn 中 remote 行的 host/port）改为数据库驱动。
-- 单例行（id 恒为 TRUE），由「客户端接入」页面显式维护；新环境不预置任何部署地址。
CREATE TABLE IF NOT EXISTS client_endpoints (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  remote_host TEXT NOT NULL,
  remote_port INTEGER NOT NULL CHECK (remote_port BETWEEN 1 AND 65535),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
