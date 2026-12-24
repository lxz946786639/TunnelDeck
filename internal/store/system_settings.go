package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// SystemSettings is the single source of truth for globally editable policy.
// All fields are business configuration and intentionally live in PostgreSQL,
// not in process environment variables.
type SystemSettings struct {
	DefaultAccountType           string     `json:"default_account_type"`
	TempAccountDefaultDays       int        `json:"temp_account_default_days"`
	CertificateAssetLimitPerUser int        `json:"certificate_limit_per_user"`
	PasswordMinLength            int        `json:"password_min_length"`
	CertExpiryWarnDays           []int      `json:"cert_expiry_warn_days"`
	AccountExpiryWarnDays        int        `json:"account_expiry_warn_days"`
	SessionIdleMinutes           int        `json:"session_idle_minutes"`
	SessionAbsoluteMinutes       int        `json:"session_absolute_minutes"`
	LoginLimit                   int        `json:"login_limit"`
	LoginLockMinutes             int        `json:"login_lock_minutes"`
	AuditRetentionDays           int        `json:"audit_retention_days"`
	ConnectionRetentionDays      int        `json:"connection_retention_days"`
	BackupRetentionDays          int        `json:"backup_retention_days"`
	NotificationRetentionDays    int        `json:"notification_retention_days"`
	RPOTarget                    string     `json:"rpo_target"`
	RTOTarget                    string     `json:"rto_target"`
	UpdatedBy                    *uuid.UUID `json:"updated_by,omitempty"`
	UpdatedAt                    time.Time  `json:"updated_at"`
}

const (
	MinSystemPasswordLength = 6
	MaxSystemPasswordLength = 128
	MaxSystemTextLength     = 120
)

// DefaultSystemSettings must stay aligned with migrations/017, 027 and 029.
func DefaultSystemSettings() SystemSettings {
	return SystemSettings{
		DefaultAccountType:           "long",
		TempAccountDefaultDays:       7,
		CertificateAssetLimitPerUser: 3,
		PasswordMinLength:            6,
		CertExpiryWarnDays:           []int{30, 14, 7, 1},
		AccountExpiryWarnDays:        3,
		SessionIdleMinutes:           30,
		SessionAbsoluteMinutes:       720,
		LoginLimit:                   5,
		LoginLockMinutes:             15,
		AuditRetentionDays:           180,
		ConnectionRetentionDays:      90,
		BackupRetentionDays:          30,
		NotificationRetentionDays:    30,
		RPOTarget:                    "",
		RTOTarget:                    "",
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

func (s SystemSettings) MaxCertificateWarningDays() int {
	maxDays := 0
	for _, days := range s.CertExpiryWarnDays {
		if days > maxDays {
			maxDays = days
		}
	}
	return maxDays
}

func (s SystemSettings) validate() error {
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
	if len(strings.TrimSpace(s.RPOTarget)) > MaxSystemTextLength || len(strings.TrimSpace(s.RTOTarget)) > MaxSystemTextLength {
		return fmt.Errorf("RPO/RTO 目标说明不能超过 %d 个字符", MaxSystemTextLength)
	}
	return nil
}

func (s *SystemSettings) normalize() {
	s.DefaultAccountType = strings.TrimSpace(s.DefaultAccountType)
	s.RPOTarget = strings.TrimSpace(s.RPOTarget)
	s.RTOTarget = strings.TrimSpace(s.RTOTarget)
	sort.Slice(s.CertExpiryWarnDays, func(i, j int) bool {
		return s.CertExpiryWarnDays[i] > s.CertExpiryWarnDays[j]
	})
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
		return value
	}
	return DefaultSystemSettings()
}

func (s *Store) setSystemSettingsCache(value SystemSettings) {
	copied := value
	copied.CertExpiryWarnDays = append([]int(nil), value.CertExpiryWarnDays...)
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
	err := s.DB.QueryRowContext(ctx, `
		SELECT default_account_type, temp_account_default_days, certificate_limit_per_user,
		       password_min_length, cert_expiry_warn_days, account_expiry_warn_days, session_idle_minutes,
		       session_absolute_minutes, login_limit, login_lock_minutes,
		       audit_retention_days, connection_retention_days, backup_retention_days, notification_retention_days,
		       rpo_target, rto_target, updated_by, updated_at
		FROM system_settings WHERE id = true`).Scan(
		&value.DefaultAccountType, &value.TempAccountDefaultDays, &value.CertificateAssetLimitPerUser,
		&value.PasswordMinLength, &warnDays, &value.AccountExpiryWarnDays, &value.SessionIdleMinutes,
		&value.SessionAbsoluteMinutes, &value.LoginLimit, &value.LoginLockMinutes,
		&value.AuditRetentionDays, &value.ConnectionRetentionDays, &value.BackupRetentionDays, &value.NotificationRetentionDays,
		&value.RPOTarget, &value.RTOTarget, &value.UpdatedBy, &value.UpdatedAt,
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
	value.normalize()
	if err := value.validate(); err != nil {
		return DefaultSystemSettings(), fmt.Errorf("系统策略配置无效: %w", err)
	}
	s.setSystemSettingsCache(value)
	return value, nil
}

func (s *Store) PrimeSystemSettings(ctx context.Context) error {
	_, err := s.GetSystemSettings(ctx)
	return err
}

func (s *Store) SaveSystemSettings(ctx context.Context, input SystemSettings, actorID *uuid.UUID) (SystemSettings, error) {
	input.UpdatedBy = actorID
	input.UpdatedAt = time.Now().UTC()
	input.normalize()
	if err := input.validate(); err != nil {
		return DefaultSystemSettings(), err
	}
	warnDays, err := json.Marshal(input.CertExpiryWarnDays)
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
		  audit_retention_days = $11,
		  connection_retention_days = $12,
		  backup_retention_days = $13,
		  notification_retention_days = $14,
		  rpo_target = $15,
		  rto_target = $16,
		  updated_by = $17,
		  updated_at = $18
		WHERE id = true`,
		input.DefaultAccountType, input.TempAccountDefaultDays, input.CertificateAssetLimitPerUser,
		input.PasswordMinLength, warnDays, input.AccountExpiryWarnDays, input.SessionIdleMinutes, input.SessionAbsoluteMinutes,
		input.LoginLimit, input.LoginLockMinutes, input.AuditRetentionDays,
		input.ConnectionRetentionDays, input.BackupRetentionDays, input.NotificationRetentionDays, input.RPOTarget,
		input.RTOTarget, updatedBy, input.UpdatedAt)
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
