package operations

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"time"

	"ovpn-admin/internal/store"
)

// Alerter evaluates alert rules against the current system state and creates
// or merges alerts. It runs as a background goroutine.
type Alerter struct {
	Store    *store.Store
	Interval time.Duration
}

func (a *Alerter) Run(ctx context.Context) {
	if a.Interval <= 0 {
		a.Interval = 60 * time.Second
	}
	ticker := time.NewTicker(a.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := a.evaluate(ctx); err != nil {
				log.Printf("alerter: %v", err)
			}
		}
	}
}

// CertExpiringFingerprintPrefix is the stable fingerprint prefix for the
// certificate expiry alert of one common name. The ExpiryWorker owns this
// rule; the alerter only closes alerts whose certificate is no longer
// expiring, so the two workers cannot fight over the same fingerprint.
const CertExpiringFingerprintPrefix = "cert-expiring:"

func (a *Alerter) evaluate(ctx context.Context) error {
	// Certificate expiry alerts are owned by ExpiryWorker (see expiry.go).
	// Only stale alerts whose certificate is no longer expiring are closed
	// here.
	if err := a.resolveStaleCertificateAlerts(ctx); err != nil {
		return err
	}

	// Address pool usage alert.
	usage, err := a.Store.PoolUsageStats(ctx)
	if err != nil {
		return err
	}
	if usage.UsageRatio > 0.8 {
		if _, _, err := a.Store.UpsertAlert(ctx, "pool_low", "warning", "pool:"+usage.PoolID.String(), "pool", &usage.PoolID,
			"地址池可用 IP 不足",
			fmt.Sprintf("地址池「%s」使用率已达 %.0f%%（%d/%d），建议扩容或清理。", usage.Name, usage.UsageRatio*100, usage.Used, usage.Total),
			map[string]any{"label": "前往网络管理", "to": "/admin/network"},
			map[string]any{"pool": usage.Name, "ratio": usage.UsageRatio},
		); err != nil {
			return err
		}
	} else if fp, ok := a.openPoolFingerprint(ctx); ok {
		// Condition disappeared: close the open pool alert.
		if _, err := a.Store.ResolveAlerts(ctx, []string{fp}, "条件已消失，系统自动解决"); err != nil {
			return err
		}
	}

	// Global push conflict alert.
	conflicts, err := a.Store.CheckGlobalPushConflicts(ctx)
	if err != nil {
		return err
	}
	if len(conflicts) > 0 {
		if _, _, err := a.Store.UpsertAlert(ctx, "global_push_conflict", "info", "global-push", "system", nil,
			"分流策略与全局默认可能不一致",
			fmt.Sprintf("检测到 %d 台设备使用分流（split tunnel），全局默认路由变更后可能产生偏差，请核对。", len(conflicts)),
			map[string]any{"label": "前往设备与证书", "to": "/admin/devices"},
			map[string]any{"count": len(conflicts)},
		); err != nil {
			return err
		}
	} else if _, err := a.Store.ResolveAlerts(ctx, []string{"global-push"}, "条件已消失，系统自动解决"); err != nil {
		return err
	}
	return nil
}

// resolveStaleCertificateAlerts closes certificate expiry alerts whose
// certificate is no longer within the warning window (renewed or revoked).
func (a *Alerter) resolveStaleCertificateAlerts(ctx context.Context) error {
	fingerprints, err := a.Store.ListOpenAlertFingerprints(ctx, CertExpiringFingerprintPrefix)
	if err != nil {
		return err
	}
	if len(fingerprints) == 0 {
		return nil
	}
	settings := a.Store.SystemSettingsValue()
	warnDays := settings.CertExpiryWarnDays
	if len(warnDays) == 0 {
		warnDays = store.DefaultSystemSettings().CertExpiryWarnDays
	}
	maxDays := 0
	for _, days := range warnDays {
		if days > maxDays {
			maxDays = days
		}
	}
	expiring, err := a.Store.ListExpiringCertificates(ctx, maxDays)
	if err != nil {
		return err
	}
	stillExpiring := make(map[string]struct{}, len(expiring))
	for _, cn := range expiring {
		for _, days := range warnDays {
			stillExpiring[CertExpiringFingerprintPrefix+strconv.Itoa(days)+":"+cn] = struct{}{}
		}
	}
	stale := make([]string, 0, len(fingerprints))
	for _, fp := range fingerprints {
		if _, ok := stillExpiring[fp]; !ok {
			stale = append(stale, fp)
		}
	}
	if _, err := a.Store.ResolveAlerts(ctx, stale, "条件已消失，系统自动解决"); err != nil {
		return err
	}
	return nil
}

// openPoolFingerprint returns the fingerprint of the open pool alert, if any.
func (a *Alerter) openPoolFingerprint(ctx context.Context) (string, bool) {
	fingerprints, err := a.Store.ListOpenAlertFingerprints(ctx, "pool:")
	if err != nil || len(fingerprints) == 0 {
		return "", false
	}
	return fingerprints[0], true
}
