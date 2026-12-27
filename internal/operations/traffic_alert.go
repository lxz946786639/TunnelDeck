package operations

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/store"
)

// TrafficAnomalyFingerprintPrefix is the stable fingerprint prefix for the
// per-certificate traffic anomaly alert. The fingerprint carries the
// certificate asset ID so repeated breaches merge into one open alert.
const TrafficAnomalyFingerprintPrefix = "traffic-anomaly:"

const (
	// trafficAlertCurrentWindow is the recent window whose per-second rate
	// is compared against the certificate baseline.
	trafficAlertCurrentWindow = 5 * time.Minute
	// trafficAlertBaselineWindow is the history window used to derive the
	// per-certificate baseline (P95 of active-minute rates).
	trafficAlertBaselineWindow = 7 * 24 * time.Hour
	// trafficAlertMinActiveMinutes is the minimum baseline history before the
	// multiplier rule applies; below it only the absolute cap can fire.
	trafficAlertMinActiveMinutes = 60
	// trafficAlertDebounceRounds is the number of consecutive evaluation
	// rounds that must agree before an alert is raised or resolved.
	trafficAlertDebounceRounds = 2
)

// TrafficAlerter evaluates per-certificate traffic against the certificate's
// own baseline and raises/merges/closes alerts accordingly. It runs as a
// background goroutine inside the api-housekeeping leadership lease.
type TrafficAlerter struct {
	Store    *store.Store
	Interval time.Duration

	// state tracks consecutive breach/normal rounds per certificate asset.
	// It is process-local: after a restart the debounce simply needs to
	// rebuild two consecutive rounds again.
	state map[uuid.UUID]trafficAlertState
}

type trafficAlertState struct {
	breach int
	normal int
}

func (a *TrafficAlerter) Run(ctx context.Context) {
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
			if err := a.EvaluateOnce(ctx); err != nil {
				log.Printf("traffic alerter: %v", err)
			}
		}
	}
}

// EvaluateOnce runs one detection round. It is exported for tests.
func (a *TrafficAlerter) EvaluateOnce(ctx context.Context) error {
	settings := a.Store.SystemSettingsValue()
	if !settings.TrafficAlertEnabled {
		return nil
	}
	rates, err := a.Store.CertificateTrafficRates(ctx, trafficAlertCurrentWindow, trafficAlertBaselineWindow)
	if err != nil {
		return err
	}
	current := make(map[uuid.UUID]store.CertificateTrafficRate, len(rates))
	for _, rate := range rates {
		current[rate.CertificateID] = rate
	}
	if a.state == nil {
		a.state = make(map[uuid.UUID]trafficAlertState, len(current))
	}

	floorBps := settings.TrafficAlertMinRateMbps * 1e6
	capBps := settings.TrafficAlertMaxRateMbps * 1e6
	multiplier := settings.TrafficAlertBaselineMultiplier

	// Certificates that left the result set entirely (deleted asset, or no
	// samples for the whole baseline window) close any open alert once.
	var staleResolve []string
	for id, st := range a.state {
		if _, ok := current[id]; ok {
			continue
		}
		if st.breach > 0 || st.normal > 0 {
			staleResolve = append(staleResolve, TrafficAnomalyFingerprintPrefix+id.String())
		}
		delete(a.state, id)
	}

	var normalResolve []string
	for id, rate := range current {
		st := a.state[id]
		certID := id
		if trafficBreached(rate, multiplier, floorBps, capBps) {
			st.breach++
			st.normal = 0
			if st.breach >= trafficAlertDebounceRounds {
				if _, _, err := a.Store.UpsertAlert(ctx, "traffic_anomaly", "warning",
					TrafficAnomalyFingerprintPrefix+id.String(), "certificate", &certID,
					"证书异常流量",
					trafficAlertSummary(rate, multiplier, settings),
					map[string]any{"label": "查看连接历史", "to": "/admin/connections?cert=" + id.String()},
					map[string]any{
						"certificate_id": id.String(),
						"current_mbps":   rate.CurrentBps / 1e6,
						"baseline_mbps":  rate.BaselineBps / 1e6,
						"active_minutes": rate.ActiveMinutes,
						"multiplier":     multiplier,
						"floor_mbps":     settings.TrafficAlertMinRateMbps,
						"cap_mbps":       settings.TrafficAlertMaxRateMbps,
						"breach_rounds":  st.breach,
					}); err != nil {
					return err
				}
			}
		} else {
			st.normal++
			st.breach = 0
			if st.normal == trafficAlertDebounceRounds {
				normalResolve = append(normalResolve, TrafficAnomalyFingerprintPrefix+id.String())
			}
		}
		a.state[id] = st
	}

	if _, err := a.Store.ResolveAlerts(ctx, staleResolve, "证书已无流量记录，系统自动解决"); err != nil {
		return err
	}
	if _, err := a.Store.ResolveAlerts(ctx, normalResolve, "流量已恢复正常，系统自动解决"); err != nil {
		return err
	}
	return nil
}

// trafficBreached applies the agreed decision rule:
//   - baseline rule: current > multiplier × baseline AND current ≥ floor;
//     only applies when the certificate has enough baseline history;
//   - absolute cap: current ≥ cap; always applies when cap > 0 and is the
//     only rule for certificates without enough baseline history.
func trafficBreached(rate store.CertificateTrafficRate, multiplier, floorBps, capBps float64) bool {
	if capBps > 0 && rate.CurrentBps >= capBps {
		return true
	}
	hasBaseline := rate.ActiveMinutes >= trafficAlertMinActiveMinutes && rate.BaselineBps > 0
	return hasBaseline && rate.CurrentBps > multiplier*rate.BaselineBps && rate.CurrentBps >= floorBps
}

// trafficAlertSummary describes the fired rule with the live values so the
// alert list is self-explanatory without opening the detail drawer.
func trafficAlertSummary(rate store.CertificateTrafficRate, multiplier float64, settings store.SystemSettings) string {
	name := rate.CertificateName
	if name == "" {
		name = "未命名证书"
	}
	currentText := formatTrafficRate(rate.CurrentBps)
	if settings.TrafficAlertMaxRateMbps > 0 && rate.CurrentBps >= settings.TrafficAlertMaxRateMbps*1e6 {
		return fmt.Sprintf("证书「%s」当前流量 %s，达到绝对上限 %s。",
			name, currentText, formatTrafficRate(settings.TrafficAlertMaxRateMbps*1e6))
	}
	return fmt.Sprintf("证书「%s」当前流量 %s，超过自身基线 %s 的 %g 倍且不低于告警下限 %s。",
		name, currentText, formatTrafficRate(rate.BaselineBps), multiplier,
		formatTrafficRate(settings.TrafficAlertMinRateMbps*1e6))
}

func formatTrafficRate(bps float64) string {
	mbps := bps / 1e6
	switch {
	case mbps < 0.01:
		return fmt.Sprintf("%.1f Kbps", bps/1e3)
	case mbps >= 100:
		return fmt.Sprintf("%.0f Mbps", mbps)
	case mbps >= 1:
		return fmt.Sprintf("%.1f Mbps", mbps)
	default:
		return fmt.Sprintf("%.2f Mbps", mbps)
	}
}
