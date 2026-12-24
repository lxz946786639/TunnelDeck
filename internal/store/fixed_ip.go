package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"strings"

	"github.com/google/uuid"
)

// FindActiveAllocationByAddress returns the certificate holding an active static
// allocation for the requested tunnel address.
func (s *Store) FindActiveAllocationByAddress(ctx context.Context, address string) (uuid.UUID, bool, error) {
	var certificateID uuid.UUID
	err := s.DB.QueryRowContext(ctx, `
		SELECT certificate_id FROM ip_allocations
		WHERE address = $1::inet AND state IN ('reserved', 'active') LIMIT 1`, address).Scan(&certificateID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	return certificateID, err == nil, err
}

// ValidateFixedIP checks a requested tunnel address against the active pool,
// reserved network/broadcast/server addresses, other active allocations and
// addresses currently leased to online VPN sessions.
func (s *Store) ValidateFixedIP(ctx context.Context, certificateID *uuid.UUID, address string) error {
	parsed, err := netip.ParseAddr(strings.TrimSpace(address))
	if err != nil || !parsed.Is4() {
		return errors.New("invalid IP address")
	}
	pool, err := s.FindDefaultPool(ctx)
	if err != nil {
		return err
	}
	network, err := netip.ParsePrefix(pool.CIDR)
	if err != nil {
		return err
	}
	if !network.Contains(parsed) {
		return errors.New("address is outside the pool")
	}
	masked := network.Masked()
	broadcast := broadcastAddr(masked)
	if parsed == masked.Addr() || (broadcast.IsValid() && parsed == broadcast) {
		return errors.New("address is reserved network or broadcast address")
	}
	if err := s.validateFixedIPAgainstOccupants(ctx, pool, parsed, certificateID); err != nil {
		return err
	}
	return nil
}

// validateFixedIPAgainstOccupants rejects addresses held by another active
// allocation or leased to an online session. A certificate may always keep
// its own fixed allocation (reissue flows reuse it).
func (s *Store) validateFixedIPAgainstOccupants(ctx context.Context, pool IssueAddressPool, parsed netip.Addr, certificateID *uuid.UUID) error {
	if pool.ServerIP != "" {
		if server, err := netip.ParseAddr(strings.TrimSpace(pool.ServerIP)); err == nil && parsed == server {
			return errors.New("address is reserved for the VPN server")
		}
	}
	holder, occupied, err := s.FindActiveAllocationByAddress(ctx, parsed.String())
	if err != nil {
		return err
	}
	if occupied {
		if certificateID != nil && holder == *certificateID {
			return nil
		}
		return errors.New("address is already allocated")
	}
	leased, err := s.IsIPLeasedByActiveSession(ctx, parsed.String())
	if err != nil {
		return err
	}
	if leased {
		return errors.New("address is in use by an online session")
	}
	return nil
}

// IsIPLeasedByActiveSession reports whether an online VPN session currently
// holds the address as its dynamic lease. OpenVPN assigns these leases
// itself and releases them on disconnect, so a fixed allocation must not
// overlap a live lease.
func (s *Store) IsIPLeasedByActiveSession(ctx context.Context, address string) (bool, error) {
	var leased bool
	err := s.DB.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM vpn_sessions
			WHERE ended_at IS NULL AND vpn_ip = $1::inet)`, address).Scan(&leased)
	return leased, err
}

// PoolAvailableIPs lists the addresses of the default pool that can currently
// be assigned as a fixed IP, in ascending order. Network/broadcast addresses,
// the server address, active allocations and addresses leased by online
// sessions are excluded. The first entry is the natural default suggestion.
func (s *Store) PoolAvailableIPs(ctx context.Context) (IssueAddressPool, []string, error) {
	pool, err := s.FindDefaultPool(ctx)
	if err != nil {
		return IssueAddressPool{}, nil, err
	}
	network, err := netip.ParsePrefix(pool.CIDR)
	if err != nil {
		return IssueAddressPool{}, nil, err
	}
	if !network.Addr().Is4() {
		return IssueAddressPool{}, nil, errors.New("pool is not an IPv4 network")
	}
	network = network.Masked()
	hostBits := 32 - network.Bits()
	// 枚举上限 /24（254 个候选）：更大的池不适合下拉选择，直接给出明确
	// 错误而不是返回天文数字的列表。
	if hostBits < 2 || hostBits > 24 {
		return IssueAddressPool{}, nil, fmt.Errorf("address pool too large to enumerate: /%d", network.Bits())
	}
	allocated, err := s.ActiveAllocationAddresses(ctx, pool.ID)
	if err != nil {
		return IssueAddressPool{}, nil, err
	}
	sessionIPs, err := s.ActiveSessionIPs(ctx)
	if err != nil {
		return IssueAddressPool{}, nil, err
	}
	occupied := make(map[string]bool, len(allocated)+len(sessionIPs))
	for address := range allocated {
		occupied[address] = true
	}
	for _, address := range sessionIPs {
		occupied[address] = true
	}
	server, _ := netip.ParseAddr(strings.TrimSpace(pool.ServerIP))
	baseAddr := network.Addr().As4()
	base := binary.BigEndian.Uint32(baseAddr[:])
	size := uint32(1) << uint(hostBits)
	result := make([]string, 0, int(size))
	// i 从 1 开始、到 size-1 结束：跳过网络地址（偏移 0）与广播地址（偏移 size-1）。
	for i := uint32(1); i+1 < size; i++ {
		var buf [4]byte
		binary.BigEndian.PutUint32(buf[:], base+i)
		addr := netip.AddrFrom4(buf)
		if server.IsValid() && addr == server {
			continue
		}
		if occupied[addr.String()] {
			continue
		}
		result = append(result, addr.String())
	}
	return pool, result, nil
}
