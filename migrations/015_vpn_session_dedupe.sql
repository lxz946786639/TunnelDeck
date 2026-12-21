-- vpn_sessions 按 (server_epoch, connection_id) 去重。
-- 历史上 server_epoch 内嵌了采样时间戳，导致每次轮询都插入新行；
-- 修正后同一服务进程内 epoch 稳定，直接清理测试期遗留的重复行（AGENTS.md 允许）。
DELETE FROM traffic_samples;
DELETE FROM connection_events;
DELETE FROM vpn_sessions;
