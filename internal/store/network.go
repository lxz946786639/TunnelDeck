package store

import (
	"strings"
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
	DNSServers     []string  `json:"dns_servers"`
	AllowedRoutes  []string  `json:"allowed_routes"`
	AllowedDNS     []string  `json:"allowed_dns"`
	NATEnabled     bool      `json:"nat_enabled"`
	NATChain       string    `json:"nat_chain"`
	ForwardEnabled bool      `json:"forward_enabled"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// SaveNetworkDefaults stores the global defaults as a network config revision.
// It never rewrites existing certificate policies.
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
		defaults.Mode = string(domain.PolicyFullTunnel)
	}
	// Normalize legacy revisions where JSON fields were stored as null.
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

// PolicyUsageSummary counts certificates by routing policy mode.
type PolicyUsageSummary struct {
	FullTunnel  int `json:"full_tunnel"`
	SplitTunnel int `json:"split_tunnel"`
	NoPolicy    int `json:"no_policy"`
}

// PolicyUsageStats counts active certificates by their active policy mode.
func (s *Store) PolicyUsageStats(ctx context.Context) (PolicyUsageSummary, error) {
	var summary PolicyUsageSummary
	err := s.DB.QueryRowContext(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE r.mode = 'full_tunnel'),
			COUNT(*) FILTER (WHERE r.mode = 'split_tunnel'),
			COUNT(*) FILTER (WHERE r.id IS NULL)
		FROM certificates d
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

// GlobalPushConflict checks whether a certificate policy conflicts with the global
// defaults or other certificates on the same server.
type GlobalPushConflict struct {
	CertificateID   uuid.UUID `json:"certificate_id"`
	CertificateName string    `json:"certificate_name"`
	Conflict   string    `json:"conflict"`
	Detail     string    `json:"detail"`
}

// CheckGlobalPushConflicts returns certificates whose active policy conflicts with
// the global defaults. It is used before a global push to warn about drift.
func (s *Store) CheckGlobalPushConflicts(ctx context.Context) ([]GlobalPushConflict, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT d.id, d.name, r.mode, r.route_cidrs, r.dns_servers
		FROM certificates d
		JOIN routing_policy_revisions r ON r.id = d.active_routing_policy_revision_id
		WHERE d.deleted_at IS NULL AND d.state <> 'deleted'
		ORDER BY d.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	conflicts := make([]GlobalPushConflict, 0)
	for rows.Next() {
		var certificateID uuid.UUID
		var name, mode string
		var routes, dns []byte
		if err := rows.Scan(&certificateID, &name, &mode, &routes, &dns); err != nil {
			return nil, err
		}
		// A split-tunnel certificate that relies on the global default full tunnel
		// is a conflict when the global default changes.
		if mode == "split_tunnel" {
			conflicts = append(conflicts, GlobalPushConflict{
				CertificateID:   certificateID,
				CertificateName: name,
				Conflict:   "split_tunnel_drift",
				Detail:     "certificate uses split tunnel while global default may have changed",
			})
		}
	}
	return conflicts, rows.Err()
}

// ServerRoute 是服务端默认推送路由的一行（server_routes 表）。
// network/mask 分列存储（如 172.16.20.0 / 255.255.255.0），展示与推送时拼回 CIDR。
type ServerRoute struct {
	ID        uuid.UUID  `json:"id"`
	Network   string     `json:"network"`
	Mask      string     `json:"mask"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	CreatedBy *uuid.UUID `json:"created_by,omitempty"`
}

// CIDR 把 network/mask 拼回 CIDR 表示（如 172.16.20.0/24）。
// mask 存的是点分十进制掩码，这里转换为前缀长度。
func (r ServerRoute) CIDR() string {
	bits, ok := maskToBits(r.Mask)
	if !ok {
		return r.Network
	}
	return fmt.Sprintf("%s/%d", r.Network, bits)
}

// maskToBits 把点分十进制掩码转换为前缀长度。
func maskToBits(mask string) (int, bool) {
	addr, err := netip.ParseAddr(mask)
	if err != nil || !addr.Is4() {
		return 0, false
	}
	raw := addr.As4()
	bits := 0
	for _, b := range raw {
		bits += bitsPerByte[b]
	}
	return bits, true
}

// bitsPerByte 是 0-255 每个字节值对应的 1 的个数，用于掩码转前缀长度。
var bitsPerByte = [256]int{}

func init() {
	for i := 0; i < 256; i++ {
		count := 0
		v := i
		for v > 0 {
			count += v & 1
			v >>= 1
		}
		bitsPerByte[i] = count
	}
}

// cidrToNetworkMask 把 CIDR 拆成 network 地址与点分十进制掩码。
func cidrToNetworkMask(cidr string) (network, mask string, ok bool) {
	prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
	if err != nil || !prefix.Addr().Is4() || prefix.Bits() == 0 {
		return "", "", false
	}
	prefix = prefix.Masked()
	var maskBytes [4]byte
	bits := prefix.Bits()
	for i := 0; i < 4; i++ {
		if bits >= (i+1)*8 {
			maskBytes[i] = 0xFF
		} else if bits > i*8 {
			maskBytes[i] = byte(0xFF << uint(bits-i*8))
		} else {
			maskBytes[i] = 0x00
		}
	}
	return prefix.Addr().String(), netip.AddrFrom4(maskBytes).String(), true
}

// ListServerRoutes 返回全部服务端路由，按创建时间排序。
func (s *Store) ListServerRoutes(ctx context.Context) ([]ServerRoute, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, network, mask, created_at, updated_at, created_by
		FROM server_routes ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ServerRoute, 0)
	for rows.Next() {
		var route ServerRoute
		if err := rows.Scan(&route.ID, &route.Network, &route.Mask, &route.CreatedAt, &route.UpdatedAt, &route.CreatedBy); err != nil {
			return nil, err
		}
		result = append(result, route)
	}
	return result, rows.Err()
}

// ServerRouteCIDRs 返回全部服务端路由的 CIDR 列表，供签发与 NAT 使用。
func (s *Store) ServerRouteCIDRs(ctx context.Context) ([]string, error) {
	routes, err := s.ListServerRoutes(ctx)
	if err != nil {
		return nil, err
	}
	cidrs := make([]string, 0, len(routes))
	for _, route := range routes {
		cidrs = append(cidrs, route.CIDR())
	}
	return cidrs, nil
}

// CreateServerRoute 新增一条服务端路由。cidr 必须是合法 IPv4 CIDR，
// 后端拆成 network/mask 存储；重复（network+mask 相同）静默跳过并返回现有行。
func (s *Store) CreateServerRoute(ctx context.Context, cidr string, actorID *uuid.UUID) (ServerRoute, error) {
	network, mask, ok := cidrToNetworkMask(cidr)
	if !ok {
		return ServerRoute{}, fmt.Errorf("invalid route CIDR: %s", cidr)
	}
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO server_routes(id, network, mask, created_by)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (network, mask) DO NOTHING`,
		uuid.New(), network, mask, actorID)
	if err != nil {
		return ServerRoute{}, err
	}
	var route ServerRoute
	err = s.DB.QueryRowContext(ctx, `
		SELECT id, network, mask, created_at, updated_at, created_by
		FROM server_routes WHERE network = $1 AND mask = $2`,
		network, mask).
		Scan(&route.ID, &route.Network, &route.Mask, &route.CreatedAt, &route.UpdatedAt, &route.CreatedBy)
	if err != nil {
		return ServerRoute{}, err
	}
	return route, nil
}

// ImportServerRoutes 批量导入路由（原子性：全有或全无）。返回新增的路由列表，
// 已存在的 CIDR 会被跳过（不报错）。cidrs 中任一非法则整批拒绝。
func (s *Store) ImportServerRoutes(ctx context.Context, cidrs []string, actorID *uuid.UUID) ([]ServerRoute, error) {
	type pending struct{ network, mask string }
	items := make([]pending, 0, len(cidrs))
	seen := map[string]bool{}
	for _, raw := range cidrs {
		network, mask, ok := cidrToNetworkMask(raw)
		if !ok {
			return nil, fmt.Errorf("invalid route CIDR: %s", raw)
		}
		key := network + "|" + mask
		if seen[key] {
			continue
		}
		seen[key] = true
		items = append(items, pending{network, mask})
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	imported := make([]ServerRoute, 0, len(items))
	for _, item := range items {
		var route ServerRoute
		err := tx.QueryRowContext(ctx, `
			INSERT INTO server_routes(id, network, mask, created_by)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (network, mask) DO NOTHING
			RETURNING id, network, mask, created_at, updated_at, created_by`,
			uuid.New(), item.network, item.mask, actorID).
			Scan(&route.ID, &route.Network, &route.Mask, &route.CreatedAt, &route.UpdatedAt, &route.CreatedBy)
		if err == nil {
			imported = append(imported, route)
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return imported, nil
}

// DeleteServerRoute 删除一条服务端路由。
func (s *Store) DeleteServerRoute(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM server_routes WHERE id = $1`, id)
	return err
}
