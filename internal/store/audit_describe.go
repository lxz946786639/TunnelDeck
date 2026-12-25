package store

import (
	"github.com/google/uuid"
)

// auditActionLabels maps every audit action written by the API, the worker
// and legacy builds to a Chinese label for the admin audit view. Unknown
// actions fall back to the raw action string. Wording for the certificate
// lifecycle actions matches frontend/src/components/CertificateTimeline.tsx.
var auditActionLabels = map[string]string{
	// 账号
	"account.expired":           "账号到期处理",
	"user.create":               "创建账号",
	"user.register":             "用户注册",
	"user.update":               "更新账号",
	"user.disable":              "停用账号",
	"user.disabled":             "账号已停用",
	"user.restore":              "恢复账号",
	"user.renew":                "账号续期",
	"user.delete_requested":     "删除任务已提交",
	"user.deleted":              "账号已删除",
	"user.password_reset":       "重置账号密码",
	"user.profile_updated":      "更新个人资料",
	"user.import_applied":       "批量导入账号",
	"user.verification_submit":  "提交实名认证",
	"user.verification_approve": "实名认证通过",
	"user.verification_reject":  "实名认证驳回",
	// 证书
	"certificate.issue_requested":                 "签发任务已提交",
	"certificate.issued":                          "证书签发完成",
	"certificate.renew_requested":                 "续期任务已提交",
	"certificate.renewed":                         "证书续期完成",
	"certificate.rotate_requested":                "轮换任务已提交",
	"certificate.rotated":                         "证书轮换完成",
	"certificate.revoke_requested":                "吊销任务已提交",
	"certificate.revoked":                         "证书已吊销",
	"certificate.delete_requested":                "删除任务已提交",
	"certificate.deleted":                         "证书已删除",
	"certificate.config_not_ready":                "证书配置未就绪",
	"certificate.rollback_crl_failed":             "回滚时 CRL 发布失败",
	"certificate.rollback_revocation_failed":      "回滚时证书吊销失败",
	"certificate.profile_download":                "下载配置",
	"certificate.profile_download_admin":          "管理员下载配置",
	"certificate.update_profile":                  "更新证书资料",
	"certificate.vpn_credential_initial_revealed": "初始密码已读取",
	"certificate.vpn_credential_password_changed": "VPN 密码已修改",
	"certificate.vpn_credential_unlocked":         "凭据已解锁",
	"certificate.crl_published":                   "CRL 已发布",
	"certificate.temp_migration_completed":        "临时证书命名迁移完成",
	"temp_certificate.quick_requested":            "临时证书快速申请",
	// 证书申请
	"certificate_request.submit":               "提交申请",
	"certificate_request.approved":             "管理员批准",
	"certificate_request.rejected":             "管理员拒绝",
	"certificate_request.coverage_exception":   "网段覆盖例外",
	"certificate_request.auto_issue_requested": "签发任务已创建",
	"certificate_request.auto_issue_failed":    "签发任务创建失败",
	"certificate_request.password_revealed":    "一次性凭据已读取",
	// 旧版设备命名（历史数据仍会出现）
	"device.issue_requested":                 "签发任务已提交",
	"device.delete_requested":                "删除任务已提交",
	"device.deleted":                         "证书已删除",
	"device.profile_download":                "下载配置",
	"device.profile_download_admin":          "管理员下载配置",
	"device.vpn_credential_initial_revealed": "初始密码已读取",
	"device.vpn_credential_password_changed": "VPN 密码已修改",
	"device.vpn_credential_unlocked":         "凭据已解锁",
	"device.vpn_credential_enabled":          "凭据已启用",
	"device.vpn_credential_disabled":         "凭据已停用",
	"device.vpn_credential_reset":            "凭据已重置",
	"device_request.submit":                  "提交申请",
	"device_request.approved":                "管理员批准",
	"device_request.rejected":                "管理员拒绝",
	"device_request.auto_issue_requested":    "签发任务已创建",
	"device_request.auto_issue_failed":       "签发任务创建失败",
	"device_request.password_revealed":       "一次性凭据已读取",
	// 任务与运维
	"operation.create":                         "创建后台任务",
	"session.disconnect_requested":             "断开任务已提交",
	"server_config.apply_requested":            "服务配置任务已提交",
	"server_config.rollback_requested":         "配置回滚任务已提交",
	"server.config_detail_read":                "读取服务配置详情",
	"server.route_create":                      "创建服务路由",
	"server.route_delete":                      "删除服务路由",
	"server.route_import":                      "导入服务路由",
	"server.restart_requested":                 "重启任务已提交",
	"server.restart_completed":                 "服务重启完成",
	"routing_policy.adjust_requested":          "路由策略调整任务已提交",
	"network.apply_requested":                  "网络配置任务已提交",
	"network.defaults_saved":                   "保存网络默认配置",
	"network.discover_read":                    "读取网络探测结果",
	"network.discover_run":                     "运行网络探测",
	"network.nat_apply":                        "NAT 配置已应用",
	"network.nat_apply_requested":              "NAT 配置任务已提交",
	"network.nat_probe":                        "NAT 探测",
	"client_endpoint.update":                   "更新客户端接入点",
	"backup.create_requested":                  "备份任务已提交",
	"backup.created":                           "备份已创建",
	"backup.restore_requested":                 "恢复任务已提交",
	"backup.restored":                          "备份已恢复",
	"backup.uploaded":                          "备份文件已上传",
	"backup.downloaded":                        "备份已下载",
	"backup.verified":                          "备份已校验",
	"client_package.create":                    "创建客户端安装包",
	"client_package.update":                    "更新客户端安装包",
	"client_package.publish":                   "发布客户端安装包",
	"client_package.withdraw":                  "撤回客户端安装包",
	"diagnostic.run":                           "运行诊断",
	"diagnostic.completed":                     "诊断完成",
	"log.read":                                 "读取日志",
	"trash.restored":                           "回收站恢复",
	"trash.purged":                             "回收站彻底删除",
	"system.settings_updated":                  "更新系统设置",
	"system.temp_certificate_settings_updated": "更新临时证书设置",
	"system.retention_cleanup":                 "过期数据清理",
}

// auditActionLabel returns the Chinese label for an audit action, falling
// back to the raw action string for unknown or legacy values.
func auditActionLabel(action string) string {
	if label, ok := auditActionLabels[action]; ok {
		return label
	}
	return action
}

// auditDisplayColumns are the extra SELECT columns appended to every
// audit_events read. They resolve the target display name per target_type
// and the operation linked through the shared request_id. The queries must
// alias audit_events as "e" and users as "u" (actor join).
const auditDisplayColumns = `,
	       COALESCE(CASE e.target_type
	         WHEN 'certificate' THEN (SELECT COALESCE(NULLIF(c.name, ''), c.current_cn) FROM certificates c WHERE c.id = e.target_id)
	         WHEN 'user' THEN (SELECT au.username FROM users au WHERE au.id = e.target_id)
	         WHEN 'backup' THEN (SELECT b.storage_ref FROM backup_records b WHERE b.id = e.target_id)
	         WHEN 'client_package' THEN (SELECT p.name || ' ' || p.version FROM client_packages p WHERE p.id = e.target_id)
	         WHEN 'certificate_request' THEN (SELECT r.certificate_name FROM certificate_requests r WHERE r.id = e.target_id)
	         ELSE ''
	       END, '') AS target_name,
	       (SELECT o.id FROM operations o
	         WHERE o.request_id = e.request_id AND e.request_id <> ''
	         ORDER BY o.created_at DESC, o.id DESC LIMIT 1) AS operation_id`

// auditBaseColumns is the shared SELECT list for audit_events reads: the
// stored event columns plus the display columns.
const auditBaseColumns = `e.id, e.actor_id, COALESCE(u.username, ''), e.action, e.target_type, e.target_id,
	       e.request_id, e.source, e.result, e.diff, e.created_at` + auditDisplayColumns

// auditDisplayScan holds the values scanned from auditDisplayColumns after
// the base event columns.
type auditDisplayScan struct {
	TargetName  string
	OperationID *uuid.UUID
}

// applyAuditDisplay fills the read-only description fields of event from
// the display scan values, keeping the write path untouched.
func applyAuditDisplay(event *AuditEvent, action string, display auditDisplayScan) {
	event.ActionLabel = auditActionLabel(action)
	event.TargetName = display.TargetName
	event.OperationID = display.OperationID
}
