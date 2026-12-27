package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// SystemSettings is the single source of truth for globally editable policy.
// All fields are business configuration and intentionally live in PostgreSQL,
// not in process environment variables.
type SystemSettings struct {
	DefaultAccountType             string     `json:"default_account_type"`
	TempAccountDefaultDays         int        `json:"temp_account_default_days"`
	CertificateAssetLimitPerUser   int        `json:"certificate_limit_per_user"`
	TempCertEnabled                bool       `json:"temp_cert_enabled"`
	TempCertAllowedRoutes          []string   `json:"temp_cert_allowed_routes"`
	TempCertValidityHours          int        `json:"temp_cert_validity_hours"`
	TempCertLimitPerUser           int        `json:"temp_cert_limit_per_user"`
	PasswordMinLength              int        `json:"password_min_length"`
	CertExpiryWarnDays             []int      `json:"cert_expiry_warn_days"`
	AccountExpiryWarnDays          int        `json:"account_expiry_warn_days"`
	SessionIdleMinutes             int        `json:"session_idle_minutes"`
	SessionAbsoluteMinutes         int        `json:"session_absolute_minutes"`
	LoginLimit                     int        `json:"login_limit"`
	LoginLockMinutes               int        `json:"login_lock_minutes"`
	VpnAuthFailLimit               int        `json:"vpn_auth_fail_limit"`
	VpnAuthLockMinutes             int        `json:"vpn_auth_lock_minutes"`
	AuditRetentionDays             int        `json:"audit_retention_days"`
	ConnectionRetentionDays        int        `json:"connection_retention_days"`
	BackupRetentionDays            int        `json:"backup_retention_days"`
	NotificationRetentionDays      int        `json:"notification_retention_days"`
	RegistrationEnabled            bool       `json:"registration_enabled"`
	TrafficAlertEnabled            bool       `json:"traffic_alert_enabled"`
	TrafficAlertBaselineMultiplier float64    `json:"traffic_alert_baseline_multiplier"`
	TrafficAlertMinRateMbps        float64    `json:"traffic_alert_min_rate_mbps"`
	TrafficAlertMaxRateMbps        float64    `json:"traffic_alert_max_rate_mbps"`
	UpdatedBy                      *uuid.UUID `json:"updated_by,omitempty"`
	UpdatedAt                      time.Time  `json:"updated_at"`
}

const (
	MinSystemPasswordLength = 6
	MaxSystemPasswordLength = 128
)

// DefaultSystemSettings must stay aligned with migrations/017, 027, 029, 031, 033 and 038.
func DefaultSystemSettings() SystemSettings {
	return SystemSettings{
		DefaultAccountType:             "long",
		TempAccountDefaultDays:         7,
		CertificateAssetLimitPerUser:   3,
		TempCertEnabled:                true,
		TempCertAllowedRoutes:          []string{},
		TempCertValidityHours:          24,
		TempCertLimitPerUser:           1,
		PasswordMinLength:              6,
		CertExpiryWarnDays:             []int{30, 14, 7, 1},
		AccountExpiryWarnDays:          3,
		SessionIdleMinutes:             30,
		SessionAbsoluteMinutes:         720,
		LoginLimit:                     5,
		LoginLockMinutes:               15,
		VpnAuthFailLimit:               5,
		VpnAuthLockMinutes:             15,
		AuditRetentionDays:             180,
		ConnectionRetentionDays:        90,
		BackupRetentionDays:            30,
		NotificationRetentionDays:      30,
		RegistrationEnabled:            false,
		TrafficAlertEnabled:            true,
		TrafficAlertBaselineMultiplier: 3,
		TrafficAlertMinRateMbps:        10,
		TrafficAlertMaxRateMbps:        100,
	}
}

func (s SystemSettings) SessionIdle() time.Duration {
	return time.Duration(s.SessionIdleMinutes) * time.Minute
}

func (s SystemSettings) SessionAbsolute() time.Duration {
	return time.Duration(s.SessionAbsoluteMinutes) * time.Minute
}

func (s SystemSettings) LoginLock() time.Duration {
	return time.Duration(s.LoginLockMinutes) * time.Minute
}

func (s SystemSettings) VpnAuthLock() time.Duration {
	return time.Duration(s.VpnAuthLockMinutes) * time.Minute
}

func (s SystemSettings) MaxCertificateWarningDays() int {
	maxDays := 0
	for _, days := range s.CertExpiryWarnDays {
		if days > maxDays {
			maxDays = days
		}
	}
	return maxDays
}

// validateTempCertAllowedRoutes enforces that temporary certificate routes are
// selected from the network-approved routing ranges managed in 网络管理.
func validateTempCertAllowedRoutes(routes, approved []string) error {
	if len(routes) == 0 {
		return nil
	}
	approvedPrefixes := make([]netip.Prefix, 0, len(approved))
	for _, raw := range approved {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		approvedPrefixes = append(approvedPrefixes, prefix.Masked())
	}
	// 与 RoutingPolicy.Normalize 语义一致：批准范围为空表示不限制。
	if len(approvedPrefixes) == 0 {
		return nil
	}
	for _, raw := range routes {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
			return fmt.Errorf("临时证书开放网段无效: %s", raw)
		}
		prefix = prefix.Masked()
		allowed := false
		for _, candidate := range approvedPrefixes {
			if candidate.Contains(prefix.Addr()) && candidate.Bits() <= prefix.Bits() {
				allowed = true
				break
			}
		}
		if !allowed {
			return fmt.Errorf("开放网段 %s 不在网络管理的批准路由范围内", prefix)
		}
	}
	return nil
}

func validateTempCertRoutes(routes []string, vpn netip.Prefix) error {
	if len(routes) == 0 {
		return nil
	}
	policy := domain.RoutingPolicy{Mode: domain.PolicySplitTunnel, RouteCIDRs: routes}
	if _, err := policy.Normalize(nil, nil, vpn); err != nil {
		return fmt.Errorf("临时证书开放网段无效: %w", err)
	}
	return nil
}

func (s SystemSettings) validate(vpn netip.Prefix) error {
	switch s.DefaultAccountType {
	case "long", "temp":
	default:
		return errors.New("默认账号类型必须为 long 或 temp")
	}
	if s.TempAccountDefaultDays < 1 || s.TempAccountDefaultDays > 3650 {
		return errors.New("临时账号默认期限必须在 1–3650 天之间")
	}
	if s.CertificateAssetLimitPerUser < 1 || s.CertificateAssetLimitPerUser > 100 {
		return errors.New("每用户证书上限必须在 1–100 张之间")
	}
	if s.TempCertValidityHours < 1 || s.TempCertValidityHours > 720 {
		return errors.New("临时证书有效期必须在 1–720 小时之间")
	}
	if s.TempCertLimitPerUser < 1 || s.TempCertLimitPerUser > 20 {
		return errors.New("临时证书每用户上限必须在 1–20 张之间")
	}
	if err := validateTempCertRoutes(s.TempCertAllowedRoutes, vpn); err != nil {
		return err
	}
	if s.AccountExpiryWarnDays < 1 || s.AccountExpiryWarnDays > 3650 {
		return errors.New("账号到期提醒天数必须在 1–3650 天之间")
	}
	if s.PasswordMinLength < MinSystemPasswordLength || s.PasswordMinLength > MaxSystemPasswordLength {
		return fmt.Errorf("密码最小长度必须在 %d–%d 位之间", MinSystemPasswordLength, MaxSystemPasswordLength)
	}
	if len(s.CertExpiryWarnDays) == 0 || len(s.CertExpiryWarnDays) > 20 {
		return errors.New("证书到期提醒必须配置 1–20 个梯度")
	}
	seen := map[int]struct{}{}
	for _, days := range s.CertExpiryWarnDays {
		if days < 1 || days > 3650 {
			return errors.New("证书到期提醒梯度必须在 1–3650 天之间")
		}
		if _, duplicate := seen[days]; duplicate {
			return errors.New("证书到期提醒梯度不能重复")
		}
		seen[days] = struct{}{}
	}
	if s.SessionIdleMinutes < 1 || s.SessionIdleMinutes > 1440 {
		return errors.New("会话空闲时长必须在 1–1440 分钟之间")
	}
	if s.SessionAbsoluteMinutes < 1 || s.SessionAbsoluteMinutes > 14400 {
		return errors.New("会话绝对时长必须在 1–14400 分钟之间")
	}
	if s.SessionIdleMinutes > s.SessionAbsoluteMinutes {
		return errors.New("会话空闲时长不能超过会话绝对时长")
	}
	if s.LoginLimit < 1 || s.LoginLimit > 100 {
		return errors.New("登录锁定阈值必须在 1–100 次之间")
	}
	if s.LoginLockMinutes < 1 || s.LoginLockMinutes > 1440 {
		return errors.New("登录锁定时长必须在 1–1440 分钟之间")
	}
	if s.VpnAuthFailLimit < 1 || s.VpnAuthFailLimit > 100 {
		return errors.New("VPN 认证锁定阈值必须在 1–100 次之间")
	}
	if s.VpnAuthLockMinutes < 1 || s.VpnAuthLockMinutes > 1440 {
		return errors.New("VPN 认证锁定时长必须在 1–1440 分钟之间")
	}
	for name, value := range map[string]int{
		"审计记录保留期限": s.AuditRetentionDays,
		"连接记录保留期限": s.ConnectionRetentionDays,
		"备份保留期限":   s.BackupRetentionDays,
		"通知保留期限":   s.NotificationRetentionDays,
	} {
		if value != 0 && (value < 1 || value > 3650) {
			return fmt.Errorf("%s必须为 0（禁用）或 1–3650 天", name)
		}
	}
	if s.TrafficAlertBaselineMultiplier < 1 || s.TrafficAlertBaselineMultiplier > 1000 {
		return errors.New("异常流量基线倍数必须在 1–1000 之间")
	}
	if s.TrafficAlertMinRateMbps < 0 || s.TrafficAlertMinRateMbps > 100000 {
		return errors.New("异常流量告警下限必须在 0–100000 Mbps 之间")
	}
	if s.TrafficAlertMaxRateMbps < 0 || s.TrafficAlertMaxRateMbps > 100000 {
		return errors.New("异常流量告警上限必须为 0（禁用）或 0–100000 Mbps 之间的值")
	}
	if s.TrafficAlertMaxRateMbps > 0 && s.TrafficAlertMaxRateMbps < s.TrafficAlertMinRateMbps {
		return errors.New("异常流量告警上限不能低于下限")
	}
	return nil
}

func (s *SystemSettings) normalize() {
	s.DefaultAccountType = strings.TrimSpace(s.DefaultAccountType)
	if s.TempCertAllowedRoutes == nil {
		s.TempCertAllowedRoutes = []string{}
	} else {
		clean := make([]string, 0, len(s.TempCertAllowedRoutes))
		seen := map[string]struct{}{}
		for _, raw := range s.TempCertAllowedRoutes {
			trimmed := strings.TrimSpace(raw)
			prefix, err := netip.ParsePrefix(trimmed)
			if err != nil {
				clean = append(clean, trimmed)
				continue
			}
			key := prefix.Masked().String()
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			clean = append(clean, key)
		}
		sort.Strings(clean)
		s.TempCertAllowedRoutes = clean
	}
	sort.Slice(s.CertExpiryWarnDays, func(i, j int) bool {
		return s.CertExpiryWarnDays[i] > s.CertExpiryWarnDays[j]
	})
}

func (s *Store) validateSettingsVPNPrefix(ctx context.Context) (netip.Prefix, error) {
	if s == nil || s.DB == nil {
		return netip.Prefix{}, nil
	}
	pool, err := s.FindDefaultPool(ctx)
	if errors.Is(err, errNoPool) {
		return netip.Prefix{}, nil
	}
	if err != nil {
		return netip.Prefix{}, err
	}
	prefix, err := netip.ParsePrefix(strings.TrimSpace(pool.CIDR))
	if err != nil {
		return netip.Prefix{}, nil
	}
	return prefix.Masked(), nil
}

func (s *Store) SystemSettingsValue() SystemSettings {
	if s == nil {
		return DefaultSystemSettings()
	}
	if s.systemSettings != nil {
		value := *s.systemSettings.Load()
		if value.CertExpiryWarnDays != nil {
			value.CertExpiryWarnDays = append([]int(nil), value.CertExpiryWarnDays...)
		}
		if value.TempCertAllowedRoutes != nil {
			value.TempCertAllowedRoutes = append([]string(nil), value.TempCertAllowedRoutes...)
		}
		return value
	}
	return DefaultSystemSettings()
}

func (s *Store) setSystemSettingsCache(value SystemSettings) {
	copied := value
	copied.CertExpiryWarnDays = append([]int(nil), value.CertExpiryWarnDays...)
	if value.TempCertAllowedRoutes != nil {
		copied.TempCertAllowedRoutes = append([]string(nil), value.TempCertAllowedRoutes...)
	}
	if s.systemSettings == nil {
		s.systemSettings = &atomic.Pointer[SystemSettings]{}
	}
	s.systemSettings.Store(&copied)
}

// GetSystemSettings reads the singleton row and refreshes the in-process cache.
// The migration guarantees exactly one row; missing rows return the built-in
// defaults without writing them, which also keeps read paths usable during a
// rolling startup before migration completes.
func (s *Store) GetSystemSettings(ctx context.Context) (SystemSettings, error) {
	if s == nil || s.DB == nil {
		return DefaultSystemSettings(), errors.New("system settings store is unavailable")
	}
	var value SystemSettings
	var warnDays []byte
	var routesJSON []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT default_account_type, temp_account_default_days, certificate_limit_per_user,
		       password_min_length, cert_expiry_warn_days, account_expiry_warn_days, session_idle_minutes,
		       session_absolute_minutes, login_limit, login_lock_minutes,
		       vpn_auth_fail_limit, vpn_auth_lock_minutes,
		       audit_retention_days, connection_retention_days, backup_retention_days, notification_retention_days,
		       temp_cert_enabled, temp_cert_allowed_routes, temp_cert_validity_hours, temp_cert_limit_per_user,
		       registration_enabled, updated_by, updated_at,
		       traffic_alert_enabled, traffic_alert_baseline_multiplier, traffic_alert_min_rate_mbps, traffic_alert_max_rate_mbps
		FROM system_settings WHERE id = true`).Scan(
		&value.DefaultAccountType, &value.TempAccountDefaultDays, &value.CertificateAssetLimitPerUser,
		&value.PasswordMinLength, &warnDays, &value.AccountExpiryWarnDays, &value.SessionIdleMinutes,
		&value.SessionAbsoluteMinutes, &value.LoginLimit, &value.LoginLockMinutes,
		&value.VpnAuthFailLimit, &value.VpnAuthLockMinutes,
		&value.AuditRetentionDays, &value.ConnectionRetentionDays, &value.BackupRetentionDays, &value.NotificationRetentionDays,
		&value.TempCertEnabled, &routesJSON, &value.TempCertValidityHours, &value.TempCertLimitPerUser,
		&value.RegistrationEnabled, &value.UpdatedBy, &value.UpdatedAt,
		&value.TrafficAlertEnabled, &value.TrafficAlertBaselineMultiplier, &value.TrafficAlertMinRateMbps, &value.TrafficAlertMaxRateMbps,
	)
	if errors.Is(err, sql.ErrNoRows) {
		value = DefaultSystemSettings()
		s.setSystemSettingsCache(value)
		return value, nil
	}
	if err != nil {
		return DefaultSystemSettings(), err
	}
	if len(warnDays) == 0 {
		value.CertExpiryWarnDays = DefaultSystemSettings().CertExpiryWarnDays
	} else if err := json.Unmarshal(warnDays, &value.CertExpiryWarnDays); err != nil {
		return DefaultSystemSettings(), fmt.Errorf("解析证书到期提醒梯度失败: %w", err)
	}
	if len(routesJSON) > 0 {
		if err := json.Unmarshal(routesJSON, &value.TempCertAllowedRoutes); err != nil {
			return DefaultSystemSettings(), fmt.Errorf("解析临时证书开放网段失败: %w", err)
		}
	}
	vpn, err := s.validateSettingsVPNPrefix(ctx)
	if err != nil {
		return DefaultSystemSettings(), err
	}
	value.normalize()
	if err := value.validate(vpn); err != nil {
		return DefaultSystemSettings(), fmt.Errorf("系统策略配置无效: %w", err)
	}
	s.setSystemSettingsCache(value)
	return value, nil
}

// SaveTempCertificateSettings updates only the temporary certificate settings
// while preserving the full general settings form.
func (s *Store) SaveTempCertificateSettings(ctx context.Context, enabled bool, allowedRoutes []string, validityHours, limitPerUser int, actorID *uuid.UUID) (SystemSettings, error) {
	current, err := s.GetSystemSettings(ctx)
	if err != nil {
		return DefaultSystemSettings(), err
	}
	current.TempCertEnabled = enabled
	current.TempCertAllowedRoutes = append([]string(nil), allowedRoutes...)
	current.TempCertValidityHours = validityHours
	current.TempCertLimitPerUser = limitPerUser
	current.normalize()
	if enabled {
		if len(current.TempCertAllowedRoutes) == 0 {
			return DefaultSystemSettings(), errors.New("启用临时证书时至少选择一个开放网段")
		}
		defaults, err := s.LatestNetworkDefaults(ctx)
		if err != nil {
			return DefaultSystemSettings(), fmt.Errorf("读取网络批准路由范围失败: %w", err)
		}
		if err := validateTempCertAllowedRoutes(current.TempCertAllowedRoutes, defaults.AllowedRoutes); err != nil {
			return DefaultSystemSettings(), err
		}
	}
	return s.saveSystemSettings(ctx, current, actorID, false)
}

func (s *Store) PrimeSystemSettings(ctx context.Context) error {
	_, err := s.GetSystemSettings(ctx)
	return err
}

func (s *Store) SaveSystemSettings(ctx context.Context, input SystemSettings, actorID *uuid.UUID) (SystemSettings, error) {
	return s.saveSystemSettings(ctx, input, actorID, true)
}

func (s *Store) saveSystemSettings(ctx context.Context, input SystemSettings, actorID *uuid.UUID, preserveTempFields bool) (SystemSettings, error) {
	if s == nil || s.DB == nil {
		return DefaultSystemSettings(), errors.New("system settings store is unavailable")
	}
	if preserveTempFields {
		var current SystemSettings
		var routesJSON []byte
		err := s.DB.QueryRowContext(ctx, `SELECT temp_cert_enabled, temp_cert_allowed_routes, temp_cert_validity_hours, temp_cert_limit_per_user FROM system_settings WHERE id = true`).Scan(
			&current.TempCertEnabled, &routesJSON, &current.TempCertValidityHours, &current.TempCertLimitPerUser)
		if err == nil {
			if len(routesJSON) > 0 {
				_ = json.Unmarshal(routesJSON, &current.TempCertAllowedRoutes)
			}
			input.TempCertEnabled = current.TempCertEnabled
			input.TempCertAllowedRoutes = current.TempCertAllowedRoutes
			input.TempCertValidityHours = current.TempCertValidityHours
			input.TempCertLimitPerUser = current.TempCertLimitPerUser
		}
	}
	input.UpdatedBy = actorID
	input.UpdatedAt = time.Now().UTC()
	input.normalize()
	vpn, err := s.validateSettingsVPNPrefix(ctx)
	if err != nil {
		return DefaultSystemSettings(), err
	}
	if err := input.validate(vpn); err != nil {
		return DefaultSystemSettings(), err
	}
	warnDays, err := json.Marshal(input.CertExpiryWarnDays)
	if err != nil {
		return DefaultSystemSettings(), err
	}
	routesJSON, err := json.Marshal(input.TempCertAllowedRoutes)
	if err != nil {
		return DefaultSystemSettings(), err
	}
	var updatedBy any
	if actorID != nil {
		updatedBy = *actorID
	}
	_, err = s.DB.ExecContext(ctx, `
		UPDATE system_settings SET
		  default_account_type = $1,
		  temp_account_default_days = $2,
		  certificate_limit_per_user = $3,
		  password_min_length = $4,
		  cert_expiry_warn_days = $5,
		  account_expiry_warn_days = $6,
		  session_idle_minutes = $7,
		  session_absolute_minutes = $8,
		  login_limit = $9,
	  login_lock_minutes = $10,
	  vpn_auth_fail_limit = $11,
	  vpn_auth_lock_minutes = $12,
	  audit_retention_days = $13,
	  connection_retention_days = $14,
	  backup_retention_days = $15,
	  notification_retention_days = $16,
	  temp_cert_enabled = $17,
	  temp_cert_allowed_routes = $18,
	  temp_cert_validity_hours = $19,
	  temp_cert_limit_per_user = $20,
	  registration_enabled = $21,
	  traffic_alert_enabled = $22,
	  traffic_alert_baseline_multiplier = $23,
	  traffic_alert_min_rate_mbps = $24,
	  traffic_alert_max_rate_mbps = $25,
	  updated_by = $26,
	  updated_at = $27
		WHERE id = true`,
		input.DefaultAccountType, input.TempAccountDefaultDays, input.CertificateAssetLimitPerUser,
		input.PasswordMinLength, warnDays, input.AccountExpiryWarnDays, input.SessionIdleMinutes, input.SessionAbsoluteMinutes,
		input.LoginLimit, input.LoginLockMinutes, input.VpnAuthFailLimit, input.VpnAuthLockMinutes,
		input.AuditRetentionDays, input.ConnectionRetentionDays, input.BackupRetentionDays, input.NotificationRetentionDays,
		input.TempCertEnabled, routesJSON, input.TempCertValidityHours, input.TempCertLimitPerUser,
		input.RegistrationEnabled,
		input.TrafficAlertEnabled, input.TrafficAlertBaselineMultiplier, input.TrafficAlertMinRateMbps, input.TrafficAlertMaxRateMbps,
		updatedBy, input.UpdatedAt)
	if err != nil {
		return DefaultSystemSettings(), err
	}
	s.setSystemSettingsCache(input)
	return input, nil
}

// SystemSettingsDiff returns only fields whose JSON values changed. It is used
// exclusively for audit output and intentionally has no database dependency.
func SystemSettingsDiff(oldValue, newValue SystemSettings) map[string]any {
	oldJSON, _ := json.Marshal(oldValue)
	newJSON, _ := json.Marshal(newValue)
	var oldMap, newMap map[string]any
	_ = json.Unmarshal(oldJSON, &oldMap)
	_ = json.Unmarshal(newJSON, &newMap)
	diff := map[string]any{}
	for key, oldValue := range oldMap {
		if newValue, ok := newMap[key]; !ok || fmt.Sprint(oldValue) != fmt.Sprint(newValue) {
			diff[key] = map[string]any{"old": oldValue, "new": newValue}
		}
	}
	return diff
}
