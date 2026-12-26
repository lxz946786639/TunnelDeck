package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

// NetworkDefaults holds the server-wide routing and DNS defaults.
type NetworkDefaults struct {
	Mode           string    `json:"mode"`
	DNSServers     []string  `json:"dns_servers"`
	AllowedRoutes  []string  `json:"allowed_routes"`
	// DefaultRoutes 是 split_tunnel 模式下默认推送给客户端的网段（批准范围的子集）。
	// full_tunnel 模式下为空；为空时签发回退为全部服务端路由。
	DefaultRoutes  []string  `json:"default_routes"`
	AllowedDNS     []string  `json:"allowed_dns"`
	NATEnabled     bool      `json:"nat_enabled"`
	NATChain       string    `json:"nat_chain"`
	ForwardEnabled bool      `json:"forward_enabled"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// DefaultNATChain is the TunnelDeck-managed iptables nat chain name used
// when the administrator has not chosen one. Fresh deployments (no saved
// revision yet) report this value so the UI never shows an empty field.
const DefaultNATChain = "TunnelDeck"

// SaveNetworkDefaults stores the global defaults as a network config revision.
// It never rewrites existing certificate policies.
func (s *Store) SaveNetworkDefaults(ctx context.Context, defaults NetworkDefaults, actorID *uuid.UUID) error {
	defaults.NATChain = strings.TrimSpace(defaults.NATChain)
	if defaults.NATChain == "" {
		defaults.NATChain = DefaultNATChain
	}
	values, _ := json.Marshal(defaults)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO network_config_revisions(id, version, values, diff, actual, state, created_by)
		SELECT $1, COALESCE(MAX(version), 0) + 1, $2, '[]'::jsonb, '{}'::jsonb, 'draft', $3
		FROM network_config_revisions`, uuid.New(), values, actorID)
	return err
}

// LatestNetworkDefaults returns the newest network config revision values.
func (s *Store) LatestNetworkDefaults(ctx context.Context) (NetworkDefaults, error) {
	// Fresh deployments have no revision row; report the built-in defaults
	// (full_tunnel + TunnelDeck chain) so consumers never see empty values.
	defaults := NetworkDefaults{
		Mode:           string(domain.PolicyFullTunnel),
		DNSServers:     []string{},
		AllowedRoutes:  []string{},
		DefaultRoutes:  []string{},
		AllowedDNS:     []string{},
		NATChain:       DefaultNATChain,
	}
	var body []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT values FROM network_config_revisions
		ORDER BY version DESC LIMIT 1`).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return defaults, nil
	}
	if err != nil {
		return NetworkDefaults{}, err
	}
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
	if defaults.DefaultRoutes == nil {
		defaults.DefaultRoutes = []string{}
	}
	if defaults.AllowedDNS == nil {
		defaults.AllowedDNS = []string{}
	}
	if defaults.NATChain == "" {
		defaults.NATChain = DefaultNATChain
	}
	return defaults, nil
}

// PoolUsage reports the usage of an address pool.
//
// Total counts usable host addresses (network and broadcast excluded).
// FixedUsed counts persistent static allocations from ip_allocations;
// DynamicUsed counts distinct addresses currently leased to online VPN
// sessions (vpn_sessions.ended_at IS NULL), deduplicated against fixed
// allocations and the server address. Available subtracts the server
// address itself from the usable total.
type PoolUsage struct {
	PoolID        uuid.UUID `json:"pool_id"`
	Name          string    `json:"name"`
	CIDR          string    `json:"cidr"`
	ServerAddress string    `json:"server_address"`
	Total         int       `json:"total"`
	FixedUsed     int       `json:"fixed_used"`
	DynamicUsed   int       `json:"dynamic_used"`
	Used          int       `json:"used"`
	Available     int       `json:"available"`
	UsageRatio    float64   `json:"usage_ratio"`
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
	network = network.Masked()
	hostBits := 32 - network.Bits()
	total := 0
	if hostBits >= 2 {
		total = (1 << uint(hostBits)) - 2
	}
	allocated, err := s.ActiveAllocationAddresses(ctx, pool.ID)
	if err != nil {
		return PoolUsage{}, err
	}
	sessionIPs, err := s.ActiveSessionIPs(ctx)
	if err != nil {
		return PoolUsage{}, err
	}
	server, _ := netip.ParseAddr(strings.TrimSpace(pool.ServerIP))
	dynamic := 0
	for _, raw := range sessionIPs {
		addr, err := netip.ParseAddr(raw)
		if err != nil || !network.Contains(addr) {
			continue
		}
		if allocated[addr.String()] {
			continue
		}
		if server.IsValid() && addr == server {
			continue
		}
		dynamic++
	}
	used := len(allocated) + dynamic
	available := total - used
	if server.IsValid() {
		available--
	}
	if available < 0 {
		available = 0
	}
	ratio := 0.0
	if assignable := total - 1; assignable > 0 {
		ratio = float64(used) / float64(assignable)
	}
	return PoolUsage{
		PoolID:        pool.ID,
		Name:          pool.Name,
		CIDR:          pool.CIDR,
		ServerAddress: strings.TrimSpace(pool.ServerIP),
		Total:         total,
		FixedUsed:     len(allocated),
		DynamicUsed:   dynamic,
		Used:          used,
		Available:     available,
		UsageRatio:    ratio,
	}, nil
}

// ActiveAllocationAddresses returns the set of addresses holding a
// reserved/active allocation in the given pool.
func (s *Store) ActiveAllocationAddresses(ctx context.Context, poolID uuid.UUID) (map[string]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT host(address) FROM ip_allocations
		WHERE pool_id = $1 AND state IN ('reserved', 'active')`, poolID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return nil, err
		}
		result[address] = true
	}
	return result, rows.Err()
}

// ActiveSessionIPs returns the VPN addresses currently held by online
// (ended_at IS NULL) sessions. Callers filter by pool and dedupe.
func (s *Store) ActiveSessionIPs(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT host(vpn_ip) FROM vpn_sessions
		WHERE ended_at IS NULL AND vpn_ip IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return nil, err
		}
		result = append(result, address)
	}
	return result, rows.Err()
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

// MarshalJSON 在标准字段之外追加 cidr（前缀长度形式，如 172.16.20.0/24），
// 供前端直接用于路由勾选与批准范围校验，避免前端重复实现掩码换算。
func (r ServerRoute) MarshalJSON() ([]byte, error) {
	type alias ServerRoute
	return json.Marshal(struct {
		alias
		CIDR string `json:"cidr"`
	}{alias: alias(r), CIDR: r.CIDR()})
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
