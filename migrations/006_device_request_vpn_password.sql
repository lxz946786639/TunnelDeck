-- 006: 审批通过设备申请的一次性 VPN 密码投递。
--
-- 用户设备申请审批通过后，编排器自动签发证书并生成设备 VPN 密码。
-- 签发是异步任务，用户稍后才在申请界面查看，因此明文密码必须临时
-- 保存在申请行上（vpn_password_plain），用户查看时原子标记
-- password_revealed_at 并立即清空明文列。持久凭据表
-- device_vpn_credentials 仍然只存 Argon2ID 哈希。
-- 明文绝不写入日志、审计或任务结果。

ALTER TABLE device_requests ADD COLUMN IF NOT EXISTS vpn_username TEXT NOT NULL DEFAULT '';
ALTER TABLE device_requests ADD COLUMN IF NOT EXISTS vpn_password_plain TEXT NOT NULL DEFAULT '';
ALTER TABLE device_requests ADD COLUMN IF NOT EXISTS password_revealed_at TIMESTAMPTZ;
