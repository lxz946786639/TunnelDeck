package operations

import (
	"context"
	"errors"
	"log"
	"time"

	"tunneldeck-openvpn/internal/endpointcheck"
	"tunneldeck-openvpn/internal/store"
)

// EndpointMonitor periodically probes the effective client endpoint from the
// API container and records the result for the availability display. Only
// the elected leader runs it (leadership.Elect "api-housekeeping").
//
// Configuration (enabled/interval/window) is re-read from the database every
// round so console changes take effect without a restart: while disabled the
// worker idles on a short poll; once enabled it ticks at the configured
// interval. The Check and ResolveEndpoint hooks are injectable for tests.
type EndpointMonitor struct {
	Store *store.Store
	// ResolveEndpoint returns the effective (host, port). A ("", 0, nil)
	// result means "no endpoint exists yet" and leaves the worker idle.
	ResolveEndpoint func(ctx context.Context) (string, int, error)
	// Check runs one probe; nil defaults to endpointcheck.Check with the
	// default dial/hold timings.
	Check func(ctx context.Context, host string, port int) endpointcheck.Result
	// IdlePollInterval bounds how long the worker sleeps while monitoring is
	// disabled or no endpoint exists; defaults to 15s.
	IdlePollInterval time.Duration
}

func (m *EndpointMonitor) Run(ctx context.Context) {
	if m == nil || m.Store == nil {
		log.Printf("endpoint monitor: not configured, skipping")
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		settings, err := m.Store.GetEndpointMonitorSettings(ctx)
		if err != nil {
			log.Printf("endpoint monitor: settings read failed: %v", err)
			if !sleepCtx(ctx, m.idlePollInterval()) {
				return
			}
			continue
		}
		if !settings.Enabled {
			if !sleepCtx(ctx, m.idlePollInterval()) {
				return
			}
			continue
		}
		interval := time.Duration(settings.IntervalSeconds) * time.Second
		ticker := time.NewTicker(interval)
		for {
			select {
			case <-ctx.Done():
				ticker.Stop()
				return
			case <-ticker.C:
				updated, err := m.RunOnce(ctx)
				if err != nil {
					log.Printf("endpoint monitor: %v", err)
				}
				// Recreate the ticker when the interval changed while enabled.
				if updated.Enabled && updated.IntervalSeconds != settings.IntervalSeconds {
					ticker.Stop()
					break
				}
				if !updated.Enabled {
					ticker.Stop()
					break
				}
			}
		}
	}
}

// RunOnce executes a single monitoring round and returns the settings that
// were in effect. It is exported for tests and manual triggering.
func (m *EndpointMonitor) RunOnce(ctx context.Context) (store.EndpointMonitorSettings, error) {
	var settings store.EndpointMonitorSettings
	if m == nil || m.Store == nil {
		return settings, errors.New("endpoint monitor is not configured")
	}
	settings, err := m.Store.GetEndpointMonitorSettings(ctx)
	if err != nil {
		return settings, err
	}
	if !settings.Enabled {
		return settings, nil
	}
	if m.ResolveEndpoint == nil {
		return settings, errors.New("endpoint monitor has no endpoint resolver")
	}
	host, port, err := m.ResolveEndpoint(ctx)
	if err != nil || host == "" {
		// No effective endpoint (yet): idle without recording.
		return settings, err
	}
	check := m.Check
	if check == nil {
		check = func(ctx context.Context, h string, p int) endpointcheck.Result {
			return endpointcheck.Check(ctx, h, p, endpointcheck.DefaultDialTimeout, endpointcheck.DefaultHoldWindow)
		}
	}
	result := check(ctx, host, port)
	if result.OK {
		latency := result.LatencyMS
		if err := m.Store.InsertEndpointCheck(ctx, true, &latency, nil); err != nil {
			return settings, err
		}
	} else {
		errMsg := result.Error
		if err := m.Store.InsertEndpointCheck(ctx, false, nil, &errMsg); err != nil {
			return settings, err
		}
	}
	if _, err := m.Store.PurgeEndpointChecksOutsideWindow(ctx, settings.WindowDays); err != nil {
		return settings, err
	}
	return settings, nil
}

func (m *EndpointMonitor) idlePollInterval() time.Duration {
	if m.IdlePollInterval > 0 {
		return m.IdlePollInterval
	}
	return 15 * time.Second
}

// sleepCtx sleeps for d and reports whether the context is still alive.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
