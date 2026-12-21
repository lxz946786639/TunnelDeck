package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"ovpn-admin/internal/domain"
)

// NetworkDefaults holds the server-wide routing and DNS defaults.
type NetworkDefaults struct {
	Mode           string    `json:"mode"`
	RouteCIDRs     []string  `json:"route_cidrs"`
	DNSServers     []string  `json:"dns_servers"`
	AllowedRoutes  []string  `json:"allowed_routes"`
	AllowedDNS     []string  `json:"allowed_dns"`
	NATEnabled     bool      `json:"nat_enabled"`
	NATChain       string    `json:"nat_chain"`
	ForwardEnabled bool      `json:"forward_enabled"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// SaveNetworkDefaults stores the global defaults as a network config revision.
// It never rewrites existing device policies.
func (s *Store) SaveNetworkDefaults(ctx context.Context, defaults NetworkDefaults, actorID *uuid.UUID) error {
	values, _ := json.Marshal(defaults)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO network_config_revisions(id, version, values, diff, actual, state, created_by)
		SELECT $1, COALESCE(MAX(version), 0) + 1, $2, '[]'::jsonb, '{}'::jsonb, 'draft', $3
		FROM network_config_revisions`, uuid.New(), values, actorID)
	return err
}

// LatestNetworkDefaults returns the newest network config revision values.
func (s *Store) LatestNetworkDefaults(ctx context.Context) (NetworkDefaults, error) {
	var body []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT values FROM network_config_revisions
		ORDER BY version DESC LIMIT 1`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return NetworkDefaults{}, nil
	}
	if err != nil {
		return NetworkDefaults{}, err
	}
	defaults := NetworkDefaults{}
	if err := json.Unmarshal(body, &defaults); err != nil {
		return NetworkDefaults{}, err
	}
	if defaults.Mode != string(domain.PolicyFullTunnel) && defaults.Mode != string(domain.PolicySplitTunnel) {
		if len(defaults.RouteCIDRs) > 0 {
			defaults.Mode = string(domain.PolicySplitTunnel)
		} else {
			defaults.Mode = string(domain.PolicyFullTunnel)
		}
	}
	if defaults.Mode == string(domain.PolicyFullTunnel) {
		defaults.RouteCIDRs = []string{}
	}
	// Normalize legacy revisions where JSON fields were stored as null.
	if defaults.RouteCIDRs == nil {
		defaults.RouteCIDRs = []string{}
	}
	if defaults.DNSServers == nil {
		defaults.DNSServers = []string{}
	}
	if defaults.AllowedRoutes == nil {
		defaults.AllowedRoutes = []string{}
	}
	if defaults.AllowedDNS == nil {
		defaults.AllowedDNS = []string{}
	}
	if defaults.NATChain == "" {
		defaults.NATChain = "TunnelDeck"
	}
	return defaults, nil
}

// PoolUsage reports the usage of an address pool.
type PoolUsage struct {
	PoolID     uuid.UUID `json:"pool_id"`
	Name       string    `json:"name"`
	CIDR       string    `json:"cidr"`
	Total      int       `json:"total"`
	Used       int       `json:"used"`
	Available  int       `json:"available"`
	UsageRatio float64   `json:"usage_ratio"`
}

// PoolUsageStats returns usage statistics for the default pool.
func (s *Store) PoolUsageStats(ctx context.Context) (PoolUsage, error) {
	pool, err := s.FindDefaultPool(ctx)
	if err != nil {
		return PoolUsage{}, err
	}
	network, err := netip.ParsePrefix(pool.CIDR)
	if err != nil {
		return PoolUsage{}, err
	}
	var total, used int
	err = s.DB.QueryRowContext(ctx, `
		SELECT
			(power(2, 32 - $1::int))::int,
			(SELECT COUNT(*) FROM ip_allocations WHERE pool_id = $2 AND state IN ('reserved', 'active'))`,
		network.Bits(), pool.ID).Scan(&total, &used)
	if err != nil {
		return PoolUsage{}, err
	}
	available := total - used
	ratio := 0.0
	if total > 0 {
		ratio = float64(used) / float64(total)
	}
	return PoolUsage{
		PoolID:     pool.ID,
		Name:       pool.Name,
		CIDR:       pool.CIDR,
		Total:      total,
		Used:       used,
		Available:  available,
		UsageRatio: ratio,
	}, nil
}

// PolicyUsageSummary counts devices by routing policy mode.
type PolicyUsageSummary struct {
	FullTunnel  int `json:"full_tunnel"`
	SplitTunnel int `json:"split_tunnel"`
	NoPolicy    int `json:"no_policy"`
}

// PolicyUsageStats counts active devices by their active policy mode.
func (s *Store) PolicyUsageStats(ctx context.Context) (PolicyUsageSummary, error) {
	var summary PolicyUsageSummary
	err := s.DB.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE r.mode = 'full_tunnel'),
			COUNT(*) FILTER (WHERE r.mode = 'split_tunnel'),
			COUNT(*) FILTER (WHERE r.id IS NULL)
		FROM devices d
		LEFT JOIN routing_policy_revisions r ON r.id = d.active_routing_policy_revision_id
		WHERE d.deleted_at IS NULL AND d.state <> 'deleted'`).
		Scan(&summary.FullTunnel, &summary.SplitTunnel, &summary.NoPolicy)
	return summary, err
}

// NATStatus reports the cached state of the TunnelDeck-managed NAT chain on
// the host, as last observed by the one-shot natprobe collector.
type NATStatus struct {
	Chain          string     `json:"chain"`
	Exists         bool       `json:"exists"`
	ForwardEnabled bool       `json:"forward_enabled"`
	ProbedAt       *time.Time `json:"probed_at,omitempty"`
}

// SaveNATStatus upserts the single cached NAT status row.
func (s *Store) SaveNATStatus(ctx context.Context, status NATStatus) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO network_nat_status(id, chain, exists, forward_enabled, probed_at)
		VALUES (1, $1, $2, $3, COALESCE($4, now()))
		ON CONFLICT (id) DO UPDATE SET
			chain = EXCLUDED.chain,
			exists = EXCLUDED.exists,
			forward_enabled = EXCLUDED.forward_enabled,
			probed_at = EXCLUDED.probed_at`,
		status.Chain, status.Exists, status.ForwardEnabled, status.ProbedAt)
	return err
}

// LatestNATStatus returns the cached NAT status row, if any.
func (s *Store) LatestNATStatus(ctx context.Context) (NATStatus, bool, error) {
	var status NATStatus
	var probedAt time.Time
	err := s.DB.QueryRowContext(ctx, `
		SELECT chain, exists, forward_enabled, probed_at
		FROM network_nat_status WHERE id = 1`).Scan(&status.Chain, &status.Exists, &status.ForwardEnabled, &probedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return NATStatus{}, false, nil
	}
	if err != nil {
		return NATStatus{}, false, err
	}
	status.ProbedAt = &probedAt
	return status, true, nil
}

func mustJSON(v any) []byte {
	body, _ := json.Marshal(v)
	return body
}

// GlobalPushConflict checks whether a device policy conflicts with the global
// defaults or other devices on the same server.
type GlobalPushConflict struct {
	DeviceID   uuid.UUID `json:"device_id"`
	DeviceName string    `json:"device_name"`
	Conflict   string    `json:"conflict"`
	Detail     string    `json:"detail"`
}

// CheckGlobalPushConflicts returns devices whose active policy conflicts with
// the global defaults. It is used before a global push to warn about drift.
func (s *Store) CheckGlobalPushConflicts(ctx context.Context) ([]GlobalPushConflict, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT d.id, d.name, r.mode, r.route_cidrs, r.dns_servers
		FROM devices d
		JOIN routing_policy_revisions r ON r.id = d.active_routing_policy_revision_id
		WHERE d.deleted_at IS NULL AND d.state <> 'deleted'
		ORDER BY d.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	conflicts := make([]GlobalPushConflict, 0)
	for rows.Next() {
		var deviceID uuid.UUID
		var name, mode string
		var routes, dns []byte
		if err := rows.Scan(&deviceID, &name, &mode, &routes, &dns); err != nil {
			return nil, err
		}
		// A split-tunnel device that relies on the global default full tunnel
		// is a conflict when the global default changes.
		if mode == "split_tunnel" {
			conflicts = append(conflicts, GlobalPushConflict{
				DeviceID:   deviceID,
				DeviceName: name,
				Conflict:   "split_tunnel_drift",
				Detail:     "device uses split tunnel while global default may have changed",
			})
		}
	}
	return conflicts, rows.Err()
}

var _ = fmt.Sprintf
