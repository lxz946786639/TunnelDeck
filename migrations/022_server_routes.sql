-- server_routes 是服务端默认推送路由的唯一权威来源（方案 A）。
-- 网络管理页的 route_cidrs 字段退役，路由统一由本表管理。
CREATE TABLE IF NOT EXISTS server_routes (
  id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  network TEXT NOT NULL,
  mask TEXT NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_by UUID REFERENCES users(id),
  CONSTRAINT server_routes_network_mask_unique UNIQUE (network, mask)
);

-- 从现有 network_config_revisions 最新 route_cidrs 导入为 network + mask 两列。
-- route_cidrs 存的是 CIDR（如 "172.16.20.0/24"）：network 取 CIDR 前缀地址；
-- mask 由前缀长度构造：((1 << bits) - 1) << (32 - bits) 得到掩码整数，
-- 再按四字节拼回点分十进制文本。非法 CIDR 静默跳过。
WITH latest AS (
  SELECT jsonb_array_elements_text(values->'route_cidrs') AS cidr
  FROM network_config_revisions
  WHERE version = (SELECT MAX(version) FROM network_config_revisions)
),
parsed AS (
  SELECT
    cidr,
    ((1::bigint << masklen(cidr::inet)) - 1) << (32 - masklen(cidr::inet)) AS mask_num
  FROM latest
  WHERE cidr ~ '^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+/[0-9]+$'
    AND masklen(cidr::inet) BETWEEN 1 AND 31
)
INSERT INTO server_routes (network, mask)
SELECT
  split_part(cidr, '/', 1),
  host((
    concat(
      ((mask_num >> 24) & 255)::int, '.',
      ((mask_num >> 16) & 255)::int, '.',
      ((mask_num >> 8) & 255)::int, '.',
      (mask_num & 255)::int
    )
  )::inet)
FROM parsed
ON CONFLICT (network, mask) DO NOTHING;

-- route_cidrs 字段彻底退役：删除旧版本中残留的 route_cidrs 键。
UPDATE network_config_revisions
SET values = values - 'route_cidrs'
WHERE values ? 'route_cidrs';
