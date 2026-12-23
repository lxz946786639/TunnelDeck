package store

import (
	"context"
	"database/sql"
	"errors"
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
		WHERE address::text = $1 AND state IN ('reserved', 'active') LIMIT 1`, address).Scan(&certificateID)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	return certificateID, err == nil, err
}

// ValidateFixedIP checks a requested tunnel address against the active pool,
// reserved network/broadcast addresses and other active allocations.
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
	holder, occupied, err := s.FindActiveAllocationByAddress(ctx, parsed.String())
	if err != nil {
		return err
	}
	if occupied && (certificateID == nil || holder != *certificateID) {
		return errors.New("address is already allocated")
	}
	return nil
}