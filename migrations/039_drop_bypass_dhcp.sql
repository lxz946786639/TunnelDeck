-- 039: 移除死字段 bypass_dhcp（DHCP 兼容）。该字段从未参与生成任何
-- OpenVPN 配置，仅存储并参与摘要计算，属于废弃功能，直接删除列。
ALTER TABLE routing_policy_revisions DROP COLUMN IF EXISTS bypass_dhcp;