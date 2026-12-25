package store

import (
	"encoding/json"
	"fmt"
	"strings"

	"tunneldeck-openvpn/internal/domain"
)

// applyOperationDisplay fills the read-only description fields of op from
// the display scan values. Invalid input JSON falls back to the generic
// description instead of failing the whole read.
func applyOperationDisplay(op *domain.Operation, display operationDisplayScan) {
	op.Actor = display.Actor
	op.TargetName = display.TargetName
	op.Summary = describeOperation(op.Type, op.TargetType, display.TargetName, display.Actor, display.Input)
}

// operationTypeTitles mirrors the task type labels shown in the admin UI.
// It feeds the generic fallback description for types without a bespoke
// template below.
var operationTypeTitles = map[string]string{
	"agent_health":              "Agent 健康检查",
	"agent_status":              "Agent 状态采集",
	"ccd_read":                  "读取 CCD",
	"ccd_write":                 "写入 CCD",
	"certificate_policy_apply":  "应用路由策略",
	"certificate_issue":         "证书签发",
	"certificate_migrate_temp":  "临时证书命名迁移",
	"certificate_renew":         "证书续期",
	"certificate_rotate":        "证书轮换",
	"certificate_revoke":        "证书吊销",
	"crl_publish":               "发布 CRL",
	"user_disable":              "停用账号",
	"user_restore":              "恢复账号",
	"user_delete":               "删除用户",
	"server_config_apply":       "应用服务配置",
	"server_config_rollback":    "回滚服务配置",
	"network_apply":             "应用网络配置",
	"network_nat_apply":         "应用 NAT 配置",
	"certificate_delete":        "删除证书",
	"session_disconnect":        "断开会话",
	"backup_create":             "创建备份",
	"backup_restore":            "恢复备份",
	"server_restart":            "受控重启",
	"user_import":               "批量导入账号",
	"management_connectivity":   "管理连通性检查",
	"port_listening":            "端口监听检查",
	"tun_forwarding":            "TUN 转发检查",
	"nat_chain":                 "NAT 链检查",
	"pki_consistency":           "PKI 一致性检查",
	"ccd_consistency":           "CCD 一致性检查",
	"openvpn_status":            "OpenVPN 状态采集",
	"database_backup_status":    "数据库备份状态采集",
}

var operationTargetTypeNames = map[string]string{
	"certificate": "证书",
	"user":        "账号",
	"device":      "设备",
	"session":     "会话",
	"backup":      "备份",
	"system":      "系统",
	"network":     "网络",
}

// operationDisplayColumns are the extra SELECT columns every operation read
// path appends to resolve the actor username, the target display name and
// the frozen input payload used to describe the task. Queries using this
// fragment must alias the operations table as "operations" and LEFT JOIN
// users AS operation_actor (see operationDisplayJoin).
const operationDisplayColumns = `, COALESCE(operations.input, '{}'::jsonb) AS input_json,
		COALESCE(operation_actor.username, '') AS actor_name,
		COALESCE(CASE operations.target_type
			WHEN 'certificate' THEN (SELECT COALESCE(NULLIF(c.name, ''), c.current_cn) FROM certificates c WHERE c.id = operations.target_id)
			WHEN 'user' THEN (SELECT u.username FROM users u WHERE u.id = operations.target_id)
			WHEN 'backup' THEN (SELECT b.storage_ref FROM backup_records b WHERE b.id = operations.target_id)
			ELSE ''
		END, '') AS target_name`

const operationDisplayJoin = ` LEFT JOIN users AS operation_actor ON operation_actor.id = operations.actor_id`

// operationDisplayScan holds the values scanned from operationDisplayColumns
// after the base operation columns. Scan destinations must be passed in this
// field order: &display.Input, &display.Actor, &display.TargetName.
type operationDisplayScan struct {
	Input      json.RawMessage
	Actor      string
	TargetName string
}

// describeOperation builds a one-sentence Chinese description of what an
// operation does, from its type, resolved target name and frozen input.
// Unrecognized types and unparsable input degrade to a generic sentence;
// this function never fails.
func describeOperation(opType, targetType, targetName, actor string, input json.RawMessage) string {
	title, ok := operationTypeTitles[opType]
	if !ok {
		title = opType
	}
	fields := map[string]any{}
	if len(input) > 0 {
		_ = json.Unmarshal(input, &fields)
	}
	name := strings.TrimSpace(targetName)
	cn := inputString(fields, "common_name", "new_common_name")
	switch opType {
	case "certificate_issue":
		certName := inputCertificateName(fields)
		if certName == "" {
			certName = name
		}
		if inputString(fields, "certificate_type") == "temp" {
			return fmt.Sprintf("签发临时证书%s（通用名称 %s，有效期 %s）", quoteCN(certName), orDash(cn), inputDuration(fields, "validity_hours"))
		}
		return fmt.Sprintf("签发证书%s（通用名称 %s，有效期 %s）", quoteCN(certName), orDash(cn), inputDuration(fields, "validity_days"))
	case "certificate_renew":
		if hours := inputInt(fields, "validity_hours"); hours > 0 {
			return fmt.Sprintf("续期证书%s：重新签发并恢复使用（有效期 %d 小时）", quoteCN(firstNonEmpty(name, cn)), hours)
		}
		return fmt.Sprintf("续期证书%s：按原策略重新签发并恢复使用", quoteCN(firstNonEmpty(name, cn)))
	case "certificate_rotate":
		oldCN := inputString(fields, "old_common_name")
		newCN := inputString(fields, "new_common_name", "common_name")
		summary := fmt.Sprintf("轮换证书%s：以新通用名称重新签发", quoteCN(firstNonEmpty(name, cn)))
		if oldCN != "" && newCN != "" && oldCN != newCN {
			summary += fmt.Sprintf("（%s → %s）", oldCN, newCN)
		}
		if inputBool(fields, "publish_crl") {
			summary += "，完成后吊销旧证书并发布 CRL"
		} else {
			summary += "，完成后吊销旧证书"
		}
		return summary
	case "certificate_revoke":
		summary := fmt.Sprintf("吊销证书%s：立即停止其 VPN 接入", quoteCN(firstNonEmpty(name, cn)))
		if inputBool(fields, "publish_crl") {
			summary += "，并发布 CRL"
		}
		return summary
	case "certificate_delete":
		return fmt.Sprintf("删除证书%s：吊销其全部证书版本、断开会话并移入回收站", quoteCN(firstNonEmpty(name, cn)))
	case "certificate_migrate_temp":
		oldCN := inputString(fields, "old_common_name")
		newCN := inputString(fields, "new_common_name")
		if oldCN != "" && newCN != "" {
			return fmt.Sprintf("迁移临时证书：将旧命名 %s 重建为新命名 %s", oldCN, newCN)
		}
		return "迁移临时证书：按新命名规范重建证书身份"
	case "certificate_policy_apply":
		return fmt.Sprintf("为证书%s应用最新路由策略", quoteCN(firstNonEmpty(name, cn)))
	case "user_disable":
		return fmt.Sprintf("停用账号%s：暂停登录并吊销其全部证书", quoteCN(firstNonEmpty(name, inputString(fields, "username"))))
	case "user_restore":
		return fmt.Sprintf("恢复账号%s的正常使用", quoteCN(firstNonEmpty(name, inputString(fields, "username"))))
	case "user_delete":
		return fmt.Sprintf("删除账号%s：吊销其全部证书并删除账号", quoteCN(firstNonEmpty(name, inputString(fields, "username"))))
	case "user_import":
		return "批量导入账号"
	case "server_config_apply":
		return "应用新的服务配置版本"
	case "server_config_rollback":
		return "回滚服务配置到上一版本"
	case "network_apply":
		if ids := inputStringSlice(fields, "certificate_ids"); len(ids) > 0 {
			return fmt.Sprintf("应用网络配置：更新 %d 张证书的路由策略", len(ids))
		}
		return "应用网络配置"
	case "network_nat_apply":
		return "应用宿主 NAT 配置"
	case "session_disconnect":
		return "断开一条 VPN 活动会话"
	case "backup_create", "backup_restore":
		if inputString(fields, "backup_id") != "" || opType == "backup_restore" {
			return fmt.Sprintf("从备份恢复系统数据%s", withTarget(name, "（备份文件 %s）"))
		}
		return "创建系统备份：归档数据库与配置"
	case "server_restart":
		return "受控重启服务：重启 OpenVPN 服务并核验恢复"
	case "crl_publish":
		return "发布证书吊销列表（CRL）"
	case "agent_health":
		return "检查 Agent 服务健康状态"
	case "agent_status":
		return "采集 Agent 运行状态"
	case "ccd_read":
		return "读取 CCD 客户端配置"
	case "ccd_write":
		return "下发 CCD 客户端配置"
	}
	// Generic fallback for types without a bespoke template.
	target := operationTargetTypeNames[targetType]
	if target == "" {
		target = targetType
	}
	if name != "" {
		return fmt.Sprintf("执行%s，目标：%s %s", title, target, name)
	}
	return fmt.Sprintf("执行%s", title)
}

func inputString(fields map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := fields[key].(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func inputInt(fields map[string]any, key string) int {
	switch value := fields[key].(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		if n, err := value.Int64(); err == nil {
			return int(n)
		}
	}
	return 0
}

func inputBool(fields map[string]any, key string) bool {
	value, ok := fields[key].(bool)
	return ok && value
}

func inputStringSlice(fields map[string]any, key string) []string {
	list, ok := fields[key].([]any)
	if !ok {
		return nil
	}
	result := make([]string, 0, len(list))
	for _, item := range list {
		if text, ok := item.(string); ok {
			result = append(result, text)
		}
	}
	return result
}

// inputCertificateName reads the frozen certificate asset name from an
// issuance input payload (operations.IssueInput "certificate" object).
func inputCertificateName(fields map[string]any) string {
	cert, ok := fields["certificate"].(map[string]any)
	if !ok {
		return ""
	}
	return inputString(cert, "name")
}

// inputDuration renders the validity of an issuance input: hour-based fields
// win (temp certificates), then the type-specific key (days), then a default.
func inputDuration(fields map[string]any, key string) string {
	if hours := inputInt(fields, "validity_hours"); hours > 0 {
		return fmt.Sprintf("%d 小时", hours)
	}
	if days := inputInt(fields, key); days > 0 {
		return fmt.Sprintf("%d 天", days)
	}
	return "按默认有效期"
}

func quoteCN(name string) string {
	if name == "" {
		return ""
	}
	return "“" + name + "”"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func orDash(value string) string {
	if value == "" {
		return "—"
	}
	return value
}

// withTarget appends a parenthesized detail only when a target name exists.
func withTarget(name, format string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf(format, name)
}
