-- 016_client_endpoint.sql
-- 客户端连接地址（.ovpn 中 remote 行的 host/port）改为数据库驱动。
-- 单例行（id 恒为 TRUE），由「客户端接入」页面维护，修改后立即生效：
-- .ovpn 每次下载时实时生成，remote 值读取本表当前行。
-- 预置默认值与当前 227 部署一致（172.16.30.227:11194）。
CREATE TABLE IF NOT EXISTS client_endpoints (
  id BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (id),
  remote_host TEXT NOT NULL,
  remote_port INTEGER NOT NULL CHECK (remote_port BETWEEN 1 AND 65535),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO client_endpoints(id, remote_host, remote_port)
VALUES (TRUE, '172.16.30.227', 11194)
ON CONFLICT (id) DO NOTHING;
