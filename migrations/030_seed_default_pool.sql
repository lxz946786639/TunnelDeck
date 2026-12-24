-- 030: 播种默认地址池。
-- address_pools 表自创建以来没有种子数据：227 上的池行是手工插库的，
-- 全新环境 FindDefaultPool 找不到 active 池，地址池用量、固定 IP 校验
-- 与地址池告警都会失败。这里按 conf/server.conf（server 10.8.0.0
-- 255.255.255.0）与 internal/hostroute.Subnet 播种默认池。
-- 已存在任意 active 池（如 227 手工创建的行）或触发唯一约束冲突时跳过，
-- 不覆盖既有数据。
INSERT INTO address_pools(id, name, cidr, server_address, state)
SELECT gen_random_uuid(), 'default', '10.8.0.0/24', '10.8.0.1', 'active'
WHERE NOT EXISTS (SELECT 1 FROM address_pools WHERE state = 'active')
ON CONFLICT DO NOTHING;
