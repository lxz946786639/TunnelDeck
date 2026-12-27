package store

import (
	"context"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func validSettings() SystemSettings {
	return SystemSettings{
		DefaultAccountType:           "long",
		TempAccountDefaultDays:       7,
		CertificateAssetLimitPerUser: 3,
		TempCertEnabled:              true,
		TempCertAllowedRoutes:        []string{},
		TempCertValidityHours:        24,
		TempCertLimitPerUser:         1,
		PasswordMinLength:            6,
		CertExpiryWarnDays:           []int{30, 14, 7, 1},
		AccountExpiryWarnDays:        3,
		SessionIdleMinutes:           30,
		SessionAbsoluteMinutes:       720,
		LoginLimit:                   5,
		LoginLockMinutes:             15,
		VpnAuthFailLimit:             5,
		VpnAuthLockMinutes:           15,
		AuditRetentionDays:           180,
		ConnectionRetentionDays:      90,
		BackupRetentionDays:          30,
		NotificationRetentionDays:    30,
		TrafficAlertEnabled:           true,
		TrafficAlertBaselineMultiplier: 3,
		TrafficAlertMinRateMbps:        10,
		TrafficAlertMaxRateMbps:        0,
	}
}

func TestDefaultSystemSettingsValid(t *testing.T) {
	settings := DefaultSystemSettings()
	if err := settings.validate(netip.Prefix{}); err != nil {
		t.Fatalf("defaults must be valid: %v", err)
	}
	if settings.MaxCertificateWarningDays() != 30 {
		t.Fatalf("max warning days = %d, want 30", settings.MaxCertificateWarningDays())
	}
	if settings.AccountExpiryWarnDays != 3 {
		t.Fatalf("account warning days = %d, want 3", settings.AccountExpiryWarnDays)
	}
	// 异常流量告警默认开启，阈值沿用迁移 038 的播种值。
	if !settings.TrafficAlertEnabled {
		t.Fatal("traffic alert must default to enabled")
	}
	if settings.TrafficAlertBaselineMultiplier != 3 || settings.TrafficAlertMinRateMbps != 10 || settings.TrafficAlertMaxRateMbps != 100 {
		t.Fatalf("unexpected traffic alert defaults: %+v", settings)
	}
}

func TestSystemSettingsValidateRanges(t *testing.T) {
	cases := []struct {
		name string
		mut  func(s *SystemSettings)
	}{
		{"account type", func(s *SystemSettings) { s.DefaultAccountType = "forever" }},
		{"temp days low", func(s *SystemSettings) { s.TempAccountDefaultDays = 0 }},
		{"temp days high", func(s *SystemSettings) { s.TempAccountDefaultDays = 3651 }},
		{"account warn low", func(s *SystemSettings) { s.AccountExpiryWarnDays = 0 }},
		{"account warn high", func(s *SystemSettings) { s.AccountExpiryWarnDays = 3651 }},
		{"certificate limit low", func(s *SystemSettings) { s.CertificateAssetLimitPerUser = 0 }},
		{"certificate limit high", func(s *SystemSettings) { s.CertificateAssetLimitPerUser = 101 }},
		{"password low", func(s *SystemSettings) { s.PasswordMinLength = 5 }},
		{"password high", func(s *SystemSettings) { s.PasswordMinLength = 129 }},
		{"warn days empty", func(s *SystemSettings) { s.CertExpiryWarnDays = nil }},
		{"warn days duplicate", func(s *SystemSettings) { s.CertExpiryWarnDays = []int{30, 30} }},
		{"warn days range", func(s *SystemSettings) { s.CertExpiryWarnDays = []int{3651} }},
		{"warn days too many", func(s *SystemSettings) {
			days := make([]int, 21)
			for i := range days {
				days[i] = 3650 - i
			}
			s.CertExpiryWarnDays = days
		}},
		{"session idle low", func(s *SystemSettings) { s.SessionIdleMinutes = 0 }},
		{"session idle high", func(s *SystemSettings) { s.SessionIdleMinutes = 1441 }},
		{"session absolute high", func(s *SystemSettings) { s.SessionAbsoluteMinutes = 14401 }},
		{"idle exceeds absolute", func(s *SystemSettings) { s.SessionIdleMinutes = 1440 }},
		{"login limit low", func(s *SystemSettings) { s.LoginLimit = 0 }},
		{"login limit high", func(s *SystemSettings) { s.LoginLimit = 101 }},
		{"login lock low", func(s *SystemSettings) { s.LoginLockMinutes = 0 }},
		{"login lock high", func(s *SystemSettings) { s.LoginLockMinutes = 1441 }},
		{"vpn auth fail limit low", func(s *SystemSettings) { s.VpnAuthFailLimit = 0 }},
		{"vpn auth fail limit high", func(s *SystemSettings) { s.VpnAuthFailLimit = 101 }},
		{"vpn auth lock low", func(s *SystemSettings) { s.VpnAuthLockMinutes = 0 }},
		{"vpn auth lock high", func(s *SystemSettings) { s.VpnAuthLockMinutes = 1441 }},
		{"audit retention high", func(s *SystemSettings) { s.AuditRetentionDays = 3651 }},
		{"connection retention high", func(s *SystemSettings) { s.ConnectionRetentionDays = 3651 }},
		{"backup retention high", func(s *SystemSettings) { s.BackupRetentionDays = 3651 }},
		{"notification retention high", func(s *SystemSettings) { s.NotificationRetentionDays = 3651 }},
		{"traffic multiplier low", func(s *SystemSettings) { s.TrafficAlertBaselineMultiplier = 0.5 }},
		{"traffic multiplier high", func(s *SystemSettings) { s.TrafficAlertBaselineMultiplier = 1001 }},
		{"traffic floor negative", func(s *SystemSettings) { s.TrafficAlertMinRateMbps = -1 }},
		{"traffic floor high", func(s *SystemSettings) { s.TrafficAlertMinRateMbps = 100001 }},
		{"traffic cap negative", func(s *SystemSettings) { s.TrafficAlertMaxRateMbps = -1 }},
		{"traffic cap high", func(s *SystemSettings) { s.TrafficAlertMaxRateMbps = 100001 }},
		{"traffic cap below floor", func(s *SystemSettings) {
			s.TrafficAlertMinRateMbps = 20
			s.TrafficAlertMaxRateMbps = 10
		}},
	}
	for _, tc := range cases {
		settings := validSettings()
		tc.mut(&settings)
		if err := settings.validate(netip.Prefix{}); err == nil {
			t.Errorf("%s: expected validation failure", tc.name)
		}
	}
}

func TestSystemSettingsValidateAcceptsValid(t *testing.T) {
	settings := validSettings()
	if err := settings.validate(netip.Prefix{}); err != nil {
		t.Fatalf("valid settings rejected: %v", err)
	}
	// 0 disables retention.
	settings.AuditRetentionDays = 0
	settings.ConnectionRetentionDays = 0
	settings.BackupRetentionDays = 0
	settings.NotificationRetentionDays = 0
	if err := settings.validate(netip.Prefix{}); err != nil {
		t.Fatalf("disabled retention rejected: %v", err)
	}
	// 0 disables the absolute cap; cap equal to floor is allowed.
	settings.TrafficAlertMaxRateMbps = 0
	settings.TrafficAlertMinRateMbps = 0
	if err := settings.validate(netip.Prefix{}); err != nil {
		t.Fatalf("disabled traffic cap rejected: %v", err)
	}
	settings.TrafficAlertMaxRateMbps = 5
	settings.TrafficAlertMinRateMbps = 5
	if err := settings.validate(netip.Prefix{}); err != nil {
		t.Fatalf("traffic cap equal to floor rejected: %v", err)
	}
}

func TestSystemSettingsNormalizeWarnDays(t *testing.T) {
	settings := validSettings()
	settings.CertExpiryWarnDays = []int{1, 30, 14, 7}
	settings.normalize()
	want := []int{30, 14, 7, 1}
	for i := range want {
		if settings.CertExpiryWarnDays[i] != want[i] {
			t.Fatalf("warn days not sorted desc: %v", settings.CertExpiryWarnDays)
		}
	}
}

func TestSystemSettingsValueFallsBackToDefaults(t *testing.T) {
	var nilStore *Store
	if value := nilStore.SystemSettingsValue(); value.PasswordMinLength != 6 {
		t.Fatalf("nil store must fall back to defaults, got %+v", value)
	}
	empty := &Store{}
	if value := empty.SystemSettingsValue(); value.PasswordMinLength != 6 || len(value.CertExpiryWarnDays) != 4 {
		t.Fatalf("unprimed store must fall back to defaults, got %+v", value)
	}
}

func TestSystemSettingsSaveRejectsInvalid(t *testing.T) {
	s := &Store{}
	actor := uuid.New()
	invalid := validSettings()
	invalid.CertificateAssetLimitPerUser = 0
	if _, err := s.SaveSystemSettings(context.Background(), invalid, &actor); err == nil {
		t.Fatal("invalid save must fail")
	}
	// The cache must not have been touched by the failed save.
	if value := s.SystemSettingsValue(); value.CertificateAssetLimitPerUser != 3 {
		t.Fatalf("failed save must not modify the cache, got %+v", value)
	}
}

func TestSystemSettingsDiff(t *testing.T) {
	oldValue := validSettings()
	newValue := validSettings()
	newValue.CertificateAssetLimitPerUser = 5
	newValue.CertExpiryWarnDays = []int{14, 7}
	diff := SystemSettingsDiff(oldValue, newValue)
	if len(diff) != 2 {
		t.Fatalf("diff = %+v, want exactly 2 changed fields", diff)
	}
	certificate, ok := diff["certificate_limit_per_user"]
	if !ok {
		t.Fatal("diff must contain certificate_limit_per_user")
	}
	changes, ok := certificate.(map[string]any)
	if !ok || changes["old"] != float64(3) || changes["new"] != float64(5) {
		t.Fatalf("certificate diff = %+v", certificate)
	}
	if _, ok := diff["password_min_length"]; ok {
		t.Fatal("unchanged fields must not appear in the diff")
	}
}

func TestTempCertificateSettingsDefaultsAndValidation(t *testing.T) {
	defaults := DefaultSystemSettings()
	if !defaults.TempCertEnabled || len(defaults.TempCertAllowedRoutes) != 0 || defaults.TempCertValidityHours != 24 || defaults.TempCertLimitPerUser != 1 {
		t.Fatalf("unexpected temporary certificate defaults: %+v", defaults)
	}
	settings := validSettings()
	settings.TempCertAllowedRoutes = []string{"10.8.0.0/24"}
	if err := settings.validate(netip.Prefix{}); err != nil {
		t.Fatalf("valid CIDR rejected: %v", err)
	}
	settings.TempCertValidityHours = 0
	if err := settings.validate(netip.Prefix{}); err == nil {
		t.Fatal("validity hours 0 must be rejected")
	}
	settings.TempCertValidityHours = 721
	if err := settings.validate(netip.Prefix{}); err == nil {
		t.Fatal("validity hours 721 must be rejected")
	}
	settings.TempCertValidityHours = 24
	settings.TempCertLimitPerUser = 0
	if err := settings.validate(netip.Prefix{}); err == nil {
		t.Fatal("limit 0 must be rejected")
	}
	settings.TempCertLimitPerUser = 21
	if err := settings.validate(netip.Prefix{}); err == nil {
		t.Fatal("limit 21 must be rejected")
	}
	settings.TempCertLimitPerUser = 1
	settings.TempCertAllowedRoutes = []string{"not-a-cidr"}
	if err := settings.validate(netip.Prefix{}); err == nil {
		t.Fatal("malformed CIDR must be rejected")
	}
	settings.TempCertAllowedRoutes = []string{"10.8.0.0/24", "10.8.1.5/24"}
	if err := settings.validate(netip.MustParsePrefix("10.8.0.0/16")); err == nil {
		t.Fatal("routes conflicting with the VPN server subnet must be rejected")
	}
	settings.TempCertAllowedRoutes = []string{"10.8.0.5/24", "10.8.0.0/24", "192.168.10.0/24"}
	settings.normalize()
	if got := strings.Join(settings.TempCertAllowedRoutes, ","); got != "10.8.0.0/24,192.168.10.0/24" {
		t.Fatalf("normalize routes = %q, want canonical deduplicated sorted CIDRs", got)
	}
}

func TestTempCertificateRoutesMustStayWithinApprovedRanges(t *testing.T) {
	approved := []string{"172.16.30.0/24", "172.16.20.0/24"}
	for _, routes := range [][]string{
		{"172.16.30.0/24"},
		{"172.16.30.0/25"},
	} {
		if err := validateTempCertAllowedRoutes(routes, approved); err != nil {
			t.Fatalf("route %v inside approved range rejected: %v", routes, err)
		}
	}
	if err := validateTempCertAllowedRoutes([]string{"172.16.36.0/24"}, approved); err == nil {
		t.Fatal("route outside approved range must be rejected")
	}
	if err := validateTempCertAllowedRoutes([]string{"172.16.30.0/24", "172.16.36.0/24"}, approved); err == nil {
		t.Fatal("mixed in-range and out-of-range routes must be rejected")
	}
	if err := validateTempCertAllowedRoutes([]string{"172.16.30.0/24"}, nil); err != nil {
		t.Fatalf("empty approved allowlist means unrestricted, got: %v", err)
	}
}
