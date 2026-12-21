-- 013_alert_readable.sql
-- 告警可读性优化：告警行直接携带人类可读标题/摘要与业务跳转入口。
-- 文案与入口由后端告警生成器写入（与 detail 同源），告警中心 / 工作台 / 通知中心共用。
ALTER TABLE alerts ADD COLUMN IF NOT EXISTS title TEXT NOT NULL DEFAULT '';
ALTER TABLE alerts ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '';
ALTER TABLE alerts ADD COLUMN IF NOT EXISTS action JSONB;

-- 清理旧格式证书到期告警：旧实现用 certificate_expiring / cert:<CN> 与
-- certificate-expiring:<CN> 两套指纹重复建告警，新实现统一为
-- certificate.expiring / cert-expiring:<CN>。直接删除旧格式残留，不做兼容。
DELETE FROM alerts
WHERE code = 'certificate_expiring'
   OR (code = 'certificate.expiring' AND fingerprint NOT LIKE 'cert-expiring:%');
