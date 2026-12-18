package operations

import (
	"context"
	"log"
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

func (a *Alerter) evaluate(ctx context.Context) error {
	// Certificate expiry alerts.
	expiring, err := a.Store.ListExpiringCertificates(ctx, 30)
	if err != nil {
		return err
	}
	for _, cn := range expiring {
		if _, _, err := a.Store.UpsertAlert(ctx, "certificate_expiring", "warning", "cert:"+cn, "certificate", nil, map[string]any{"common_name": cn}); err != nil {
			return err
		}
	}

	// Address pool usage alert.
	usage, err := a.Store.PoolUsageStats(ctx)
	if err == nil && usage.UsageRatio > 0.8 {
		if _, _, err := a.Store.UpsertAlert(ctx, "pool_low", "warning", "pool:"+usage.PoolID.String(), "pool", &usage.PoolID, map[string]any{
			"pool": usage.Name, "ratio": usage.UsageRatio,
		}); err != nil {
			return err
		}
	}

	// Global push conflict alert.
	conflicts, err := a.Store.CheckGlobalPushConflicts(ctx)
	if err == nil && len(conflicts) > 0 {
		if _, _, err := a.Store.UpsertAlert(ctx, "global_push_conflict", "info", "global-push", "system", nil, map[string]any{
			"count": len(conflicts),
		}); err != nil {
			return err
		}
	}
	return nil
}
