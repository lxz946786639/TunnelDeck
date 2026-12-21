-- 014_vpn_username_readable.sql
-- VPN 用户名改为可读规则：用户设备为 "<登录名>-<设备名称>"（如 linxiuzi-OMEN），
-- 独立设备为 "<设备名称>"（如 PC01）。设备名称非唯一，重名时追加设备 UUID 前 8 位
-- 作为后缀保证 username 唯一。仅迁移旧的 vpn-<uuid> 用户名；已是新规则的行不动。

WITH base AS (
  SELECT
    c.device_id,
    CASE WHEN d.user_id IS NULL THEN btrim(d.name)
         ELSE u.username || '-' || btrim(d.name) END AS candidate
  FROM device_vpn_credentials c
  JOIN devices d ON d.id = c.device_id
  LEFT JOIN users u ON u.id = d.user_id
  WHERE d.deleted_at IS NULL
    AND c.username LIKE 'vpn-%'
),
ordered AS (
  SELECT
    device_id,
    candidate,
    row_number() OVER (PARTITION BY candidate ORDER BY device_id) AS rn
  FROM base
)
UPDATE device_vpn_credentials c
SET username = CASE
      WHEN o.rn = 1 THEN o.candidate
      ELSE o.candidate || '-' || replace(o.device_id::text, '-', '')
    END,
    updated_at = now()
FROM ordered o
WHERE c.device_id = o.device_id;
