-- certificates.last_seen_at 表示证书最近一次连接 VPN 的时间。此前没有任何
-- 代码写入该字段，导致「证书管理」的「最近连接」永远为空；本迁移从已有
-- vpn_sessions 连接记录回填历史值，此后由连接采集与认证路径持续更新。
UPDATE certificates c
SET last_seen_at = s.last_seen
FROM (
  SELECT certificate_id, MAX(COALESCE(started_at, last_sampled_at)) AS last_seen
  FROM vpn_sessions
  WHERE certificate_id IS NOT NULL
  GROUP BY certificate_id
) s
WHERE c.id = s.certificate_id
  AND (c.last_seen_at IS NULL OR c.last_seen_at < s.last_seen);
