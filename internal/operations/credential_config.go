package operations

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"tunneldeck-openvpn/internal/store"
)

const (
	DefaultValidityDays = 365
	MinValidityDays     = 1
	MaxValidityDays     = 3650
)

func NormalizeValidityDays(days int) (int, error) {
	if days == 0 {
		return DefaultValidityDays, nil
	}
	if days < MinValidityDays || days > MaxValidityDays {
		return 0, fmt.Errorf("validity_days must be between %d and %d", MinValidityDays, MaxValidityDays)
	}
	return days, nil
}

func NormalizeIssueCredentialMode(mode string) (string, error) {
	switch mode {
	case "":
		return "auto", nil
	case "auto", "manual":
		return mode, nil
	default:
		return "", errors.New("vpn_credential_mode must be auto or manual")
	}
}

func NormalizeLifecycleCredentialMode(mode string) (string, error) {
	switch mode {
	case "":
		return "keep", nil
	case "keep", "auto", "manual":
		return mode, nil
	default:
		return "", errors.New("vpn_credential_mode must be keep, auto or manual")
	}
}

func ValidateManualVpnPasswordHash(hash string) error {
	if hash == "" || !strings.HasPrefix(hash, "$argon2id$") {
		return errors.New("vpn_password_hash is invalid")
	}
	return nil
}

// ValidateManualVpnPassword checks a manually supplied VPN password against
// the minimum length configured in system settings (never below the
// store-level floor of 6).
func ValidateManualVpnPassword(password string, minLength int) error {
	if minLength < store.MinSystemPasswordLength {
		minLength = store.MinSystemPasswordLength
	}
	if len([]byte(password)) < minLength {
		return fmt.Errorf("vpn_password must be at least %d characters", minLength)
	}
	return nil
}

func AccumulatedExpiry(notAfter time.Time, days int) time.Time {
	base := notAfter
	now := time.Now().UTC()
	if base.IsZero() || base.Before(now) {
		base = now
	}
	return base.Add(time.Duration(days) * 24 * time.Hour)
}

func DaysUntil(target time.Time) int {
	remaining := time.Until(target)
	if remaining <= 0 {
		return MinValidityDays
	}
	days := int(remaining.Hours()/24 + 0.999999)
	if days < MinValidityDays {
		return MinValidityDays
	}
	return days
}
