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

	"tunneldeck-openvpn/internal/domain"
)

// IssuePolicyRevisionInput is the frozen policy payload handed to the
// orchestrator. It is validated before the revision row is written.
type IssuePolicyRevisionInput struct {
	CertificateID uuid.UUID
	Mode          domain.PolicyMode
	RouteCIDRs    []string
	DNSServers    []string
	BypassDHCP    bool
	Inherited     bool
	Source        domain.PolicySource
	CanonicalID   string
	CreatedBy     *uuid.UUID
}

// IssueCertificateInput is the persisted certificate record created after a
// successful Easy-RSA run.
type IssueCertificateInput struct {
	CertificateID  uuid.UUID
	CommonName     string
	Serial         string
	Fingerprint    string
	State          domain.CertificateState
	IssuedPolicyID uuid.UUID
	OperationID    uuid.UUID
	NotBefore      time.Time
	NotAfter       time.Time
	ConfigReady    bool
	RenewedFromID  *uuid.UUID
	Metadata       map[string]any
}

// IssueAddressPool is the minimal pool view used by allocation.
type IssueAddressPool struct {
	ID       uuid.UUID
	Name     string
	CIDR     string
	ServerIP string
	DynStart *string
	DynEnd   *string
}

var errNoPool = errors.New("no active address pool")

// broadcastAddr computes the broadcast address of an IPv4 prefix.
func broadcastAddr(prefix netip.Prefix) netip.Addr {
	if !prefix.Addr().Is4() {
		return netip.Addr{}
	}
	mask := prefix.Bits()
	addr := prefix.Addr().As4()
	var broadcast [4]byte
	for i := range broadcast {
		// 该 octet 中的主机位数：完整位于主机部的 octet 为 8，
		// 含网络位的首个混合 octet 为 1..7，完整位于网络部的 octet 为 0。
		hostBits := 8*i + 8 - mask
		switch {
		case hostBits >= 8:
			broadcast[i] = 0xFF
		case hostBits > 0:
			broadcast[i] = addr[i] | byte(0xFF>>(8-hostBits))
		default:
			broadcast[i] = addr[i]
		}
	}
	return netip.AddrFrom4(broadcast)
}

// FindPolicyRevisionByDigest returns an existing revision for a certificate with
// the same canonical digest. Issuance reuses it instead of inserting a
// duplicate when the same policy is submitted again.
func (s *Store) FindPolicyRevisionByDigest(ctx context.Context, certificateID uuid.UUID, digest string) (domain.PolicyRevision, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, certificate_id, version, schema_version, mode, route_cidrs, dns_servers,
			bypass_dhcp, inherited, source, canonical_digest, created_by, created_at, applied_at, result
		FROM routing_policy_revisions WHERE certificate_id = $1 AND canonical_digest = $2`, certificateID, digest)
	var revision domain.PolicyRevision
	var routes, dns []byte
	var mode, source string
	if err := row.Scan(&revision.ID, &revision.CertificateID, &revision.Version, &revision.SchemaVersion,
		&mode, &routes, &dns, &revision.BypassDHCP, &revision.Inherited, &source,
		&revision.CanonicalDigest, &revision.CreatedBy, &revision.CreatedAt, &revision.AppliedAt, &revision.Result); err != nil {
		return domain.PolicyRevision{}, err
	}
	revision.Mode = domain.PolicyMode(mode)
	revision.Source = domain.PolicySource(source)
	_ = json.Unmarshal(routes, &revision.RouteCIDRs)
	_ = json.Unmarshal(dns, &revision.DNSServers)
	return revision, nil
}

// CreatePolicyRevision freezes a routing policy revision for a certificate. The
// revision is immutable once written; the UNIQUE(certificate_id, version) index is
// the serialization point.
func (s *Store) CreatePolicyRevision(ctx context.Context, in IssuePolicyRevisionInput) (domain.PolicyRevision, error) {
	id := uuid.New()
	routeCIDRs := in.RouteCIDRs
	if routeCIDRs == nil {
		routeCIDRs = []string{}
	}
	dnsServers := in.DNSServers
	if dnsServers == nil {
		dnsServers = []string{}
	}
	row := s.DB.QueryRowContext(ctx, `
		INSERT INTO routing_policy_revisions(
			id, certificate_id, version, schema_version, mode, route_cidrs, dns_servers,
			bypass_dhcp, inherited, source, canonical_digest, created_by, result)
		VALUES ($1, $2,
			(SELECT COALESCE(MAX(version), 0) + 1 FROM routing_policy_revisions WHERE certificate_id = $2),
			1, $3, $4, $5, $6, $7, $8, $9, $10, 'pending')
		RETURNING id, certificate_id, version, schema_version, mode, route_cidrs, dns_servers,
			bypass_dhcp, inherited, source, canonical_digest, created_by, created_at, applied_at, result`,
		id, in.CertificateID, string(in.Mode), routeCIDRs, dnsServers, in.BypassDHCP,
		in.Inherited, string(in.Source), in.CanonicalID, in.CreatedBy)
	var revision domain.PolicyRevision
	var routes, dns []byte
	var mode, source string
	if err := row.Scan(&revision.ID, &revision.CertificateID, &revision.Version, &revision.SchemaVersion,
		&mode, &routes, &dns, &revision.BypassDHCP, &revision.Inherited, &source,
		&revision.CanonicalDigest, &revision.CreatedBy, &revision.CreatedAt, &revision.AppliedAt, &revision.Result); err != nil {
		return domain.PolicyRevision{}, err
	}
	revision.Mode = domain.PolicyMode(mode)
	revision.Source = domain.PolicySource(source)
	_ = json.Unmarshal(routes, &revision.RouteCIDRs)
	_ = json.Unmarshal(dns, &revision.DNSServers)
	return revision, nil
}

// CreateCertificateRecord stores a certificate row after the Easy-RSA run
// verified. config_ready stays false until the CCD write and read-back pass.
func (s *Store) CreateCertificateRecord(ctx context.Context, in IssueCertificateInput) (domain.CertificateVersion, error) {
	id := uuid.New()
	state := in.State
	if state == "" {
		state = domain.CertificatePending
	}
	metadata, _ := json.Marshal(in.Metadata)
	if metadata == nil {
		metadata = json.RawMessage("{}")
	}
	row := s.DB.QueryRowContext(ctx, `
		INSERT INTO certificate_versions(
			id, certificate_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_policy_revision_id, operation_id, config_ready, renewed_from_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		RETURNING id, certificate_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_at, renewed_from_id, revoked_at, issued_policy_revision_id, config_ready, operation_id`,
		id, in.CertificateID, in.CommonName, in.Serial, in.Fingerprint, state, in.NotBefore, in.NotAfter,
		nilUUID(in.IssuedPolicyID), in.OperationID, in.ConfigReady, in.RenewedFromID, metadata)
	var cert domain.CertificateVersion
	var status string
	if err := row.Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial, &cert.Fingerprint,
		&status, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt, &cert.RenewedFromID,
		&cert.RevokedAt, &cert.IssuedPolicyRevisionID, &cert.ConfigReady, &cert.OperationID); err != nil {
		return domain.CertificateVersion{}, err
	}
	cert.State = domain.CertificateState(status)
	return cert, nil
}

// nilUUID maps the zero UUID to NULL so optional foreign-key columns are
// never written with a dangling reference.
func nilUUID(id uuid.UUID) any {
	if id == uuid.Nil {
		return nil
	}
	return id
}

// FindCertificateByCN returns the newest certificate row for a common name.
func (s *Store) FindCertificateByCN(ctx context.Context, cn string) (domain.CertificateVersion, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, certificate_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_at, renewed_from_id, revoked_at, issued_policy_revision_id, config_ready, operation_id
		FROM certificate_versions WHERE common_name = $1
		ORDER BY issued_at DESC LIMIT 1`, cn)
	var cert domain.CertificateVersion
	var state string
	if err := row.Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial, &cert.Fingerprint,
		&state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt, &cert.RenewedFromID,
		&cert.RevokedAt, &cert.IssuedPolicyRevisionID, &cert.ConfigReady, &cert.OperationID); err != nil {
		return domain.CertificateVersion{}, err
	}
	cert.State = domain.CertificateState(state)
	return cert, nil
}

// MarkCertificateConfigReady flips the certificate config_ready flag only
// after the CCD write and read-back verification pass.
func (s *Store) MarkCertificateConfigReady(ctx context.Context, certificateID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE certificate_versions SET config_ready = true, state = 'valid' WHERE id = $1 AND state IN ('pending','valid')", certificateID)
	return err
}

// SetCertificateAssetConfigReady updates the certificate config_ready flag and optional CN.
// Enabling a ready configuration also reactivates the certificate: a certificate that was
// disabled by a revoked certificate becomes usable again as soon as a new
// certificate is issued for it.
func (s *Store) SetCertificateAssetConfigReady(ctx context.Context, certificateID uuid.UUID, ready bool, cn string) error {
	if cn == "" {
		_, err := s.DB.ExecContext(ctx, `
			UPDATE certificates SET config_ready = $2,
				state = CASE WHEN $2 THEN 'active' ELSE state END,
				disabled_at = CASE WHEN $2 THEN NULL ELSE disabled_at END
			WHERE id = $1`, certificateID, ready)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET config_ready = $2, current_cn = $3,
			state = CASE WHEN $2 THEN 'active' ELSE state END,
			disabled_at = CASE WHEN $2 THEN NULL ELSE disabled_at END
		WHERE id = $1`, certificateID, ready, cn)
	return err
}

// SetCertificateAssetActivePolicy points the certificate at its active policy revision.
func (s *Store) SetCertificateAssetActivePolicy(ctx context.Context, certificateID, revisionID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE certificates SET active_routing_policy_revision_id = $2 WHERE id = $1", certificateID, revisionID)
	return err
}

// MarkPolicyRevisionApplied marks a revision applied after the CCD read-back.
func (s *Store) MarkPolicyRevisionApplied(ctx context.Context, revisionID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE routing_policy_revisions SET result = 'applied', applied_at = now() WHERE id = $1", revisionID)
	return err
}

// MarkPolicyRevisionFailed marks a revision failed when issuance aborted.
func (s *Store) MarkPolicyRevisionFailed(ctx context.Context, revisionID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE routing_policy_revisions SET result = 'failed' WHERE id = $1", revisionID)
	return err
}

// FindDefaultPool returns the first active address pool, used for dynamic
// allocation and fixed IP validation.
func (s *Store) FindDefaultPool(ctx context.Context) (IssueAddressPool, error) {
	var pool IssueAddressPool
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, name, cidr::text, host(server_address), host(dynamic_start), host(dynamic_end)
		FROM address_pools WHERE state = 'active' ORDER BY created_at LIMIT 1`).
		Scan(&pool.ID, &pool.Name, &pool.CIDR, &pool.ServerIP, &pool.DynStart, &pool.DynEnd)
	if errors.Is(err, sql.ErrNoRows) {
		return IssueAddressPool{}, errNoPool
	}
	if err != nil {
		return IssueAddressPool{}, err
	}
	return pool, nil
}

// MigrateDefaultPoolSubnet repoints the default address pool at a new subnet
// and releases every reserved/active allocation that falls outside it, in a
// single transaction. The server (gateway) address moves with the subnet.
// It is idempotent: repeating it with the same CIDR updates nothing and
// releases nothing further. It returns the certificate IDs whose allocations
// were released, so callers can clean up their CCD files.
func (s *Store) MigrateDefaultPoolSubnet(ctx context.Context, cidr, serverAddress string) ([]uuid.UUID, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var poolID uuid.UUID
	var currentCIDR string
	err = tx.QueryRowContext(ctx, `
		SELECT id, cidr::text FROM address_pools WHERE state = 'active' ORDER BY created_at LIMIT 1 FOR UPDATE`).
		Scan(&poolID, &currentCIDR)
	if err != nil {
		return nil, err
	}
	if currentCIDR != cidr {
		if _, err := tx.ExecContext(ctx, `
			UPDATE address_pools SET cidr = $2::cidr, server_address = $3::inet,
				revision = revision + 1, updated_at = now()
			WHERE id = $1`, poolID, cidr, serverAddress); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `
		UPDATE ip_allocations SET state = 'released', released_at = now()
		WHERE state IN ('reserved', 'active') AND NOT (address <<= $1::cidr)
		RETURNING certificate_id`, cidr)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var released []uuid.UUID
	for rows.Next() {
		var certificateID uuid.UUID
		if err := rows.Scan(&certificateID); err != nil {
			return nil, err
		}
		released = append(released, certificateID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return released, nil
}

// ReserveIPAllocation reserves or activates an IP for a certificate inside the
// default pool. Fixed addresses are validated against the pool CIDR, reserved
// network/broadcast/server addresses, other active allocations and addresses
// leased by online sessions. Re-reserving the address a certificate already
// holds is a no-op that returns the existing address (operation retries).
func (s *Store) ReserveIPAllocation(ctx context.Context, certificateID uuid.UUID, address string) (string, error) {
	pool, err := s.FindDefaultPool(ctx)
	if err != nil {
		return "", err
	}
	network, err := netip.ParsePrefix(pool.CIDR)
	if err != nil {
		return "", err
	}
	parsed, err := netip.ParseAddr(address)
	if err != nil {
		return "", fmt.Errorf("invalid IP address")
	}
	if !network.Contains(parsed) {
		return "", fmt.Errorf("address is outside the pool")
	}
	masked := network.Masked()
	networkAddr := masked.Addr()
	broadcast := broadcastAddr(masked)
	if parsed == networkAddr || (broadcast.IsValid() && parsed == broadcast) {
		return "", fmt.Errorf("address is reserved network or broadcast address")
	}
	// 同一证书重复保留（任务重试/重签）直接返回既有地址，避免撞唯一索引。
	if holder, occupied, err := s.FindActiveAllocationByAddress(ctx, parsed.String()); err != nil {
		return "", err
	} else if occupied {
		if holder == certificateID {
			return parsed.String(), nil
		}
		return "", fmt.Errorf("address is already allocated")
	}
	if err := s.validateFixedIPAgainstOccupants(ctx, pool, parsed, &certificateID); err != nil {
		return "", err
	}
	id := uuid.New()
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO ip_allocations(id, pool_id, certificate_id, address, kind, state)
		VALUES ($1, $2, $3, $4, 'static', 'active')`,
		id, pool.ID, certificateID, address)
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

// ReleaseIPAllocation releases the active allocation for a certificate.
func (s *Store) ReleaseIPAllocation(ctx context.Context, certificateID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE ip_allocations SET state = 'released', released_at = now()
		WHERE certificate_id = $1 AND state IN ('reserved', 'active')`, certificateID)
	return err
}

// FindActiveIPAllocation returns the certificate active allocation, if any.
func (s *Store) FindActiveIPAllocation(ctx context.Context, certificateID uuid.UUID) (string, bool, error) {
	var address string
	err := s.DB.QueryRowContext(ctx, `
		SELECT host(address) FROM ip_allocations
		WHERE certificate_id = $1 AND state IN ('reserved', 'active') LIMIT 1`, certificateID).Scan(&address)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return address, true, nil
}

// SupersedeCertificates marks previous valid certificates for a certificate as
// revoked when a rotation replaces the CN.
func (s *Store) SupersedeCertificates(ctx context.Context, certificateID uuid.UUID, keepCN string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_versions SET state = 'revoked', revoked_at = now()
		WHERE certificate_id = $1 AND common_name <> $2 AND state IN ('valid', 'expiring', 'expired')`,
		certificateID, keepCN)
	return err
}

// ListPolicyRevisions returns the policy history for a certificate, newest first.
func (s *Store) ListPolicyRevisions(ctx context.Context, certificateID uuid.UUID, limit int) ([]domain.PolicyRevision, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, certificate_id, version, schema_version, mode, route_cidrs, dns_servers,
			bypass_dhcp, inherited, source, canonical_digest, created_by, created_at, applied_at, result
		FROM routing_policy_revisions WHERE certificate_id = $1
		ORDER BY version DESC LIMIT $2`, certificateID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.PolicyRevision, 0)
	for rows.Next() {
		var revision domain.PolicyRevision
		var routes, dns []byte
		var mode, source string
		if err := rows.Scan(&revision.ID, &revision.CertificateID, &revision.Version, &revision.SchemaVersion,
			&mode, &routes, &dns, &revision.BypassDHCP, &revision.Inherited, &source,
			&revision.CanonicalDigest, &revision.CreatedBy, &revision.CreatedAt, &revision.AppliedAt, &revision.Result); err != nil {
			return nil, err
		}
		revision.Mode = domain.PolicyMode(mode)
		revision.Source = domain.PolicySource(source)
		_ = json.Unmarshal(routes, &revision.RouteCIDRs)
		_ = json.Unmarshal(dns, &revision.DNSServers)
		result = append(result, revision)
	}
	return result, rows.Err()
}

// LatestPolicyRevision returns the newest revision for a certificate.
func (s *Store) LatestPolicyRevision(ctx context.Context, certificateID uuid.UUID) (domain.PolicyRevision, error) {
	rows, err := s.ListPolicyRevisions(ctx, certificateID, 1)
	if err != nil {
		return domain.PolicyRevision{}, err
	}
	if len(rows) == 0 {
		return domain.PolicyRevision{}, sql.ErrNoRows
	}
	return rows[0], nil
}

// FindPolicyRevisionByID returns one policy revision by id.
func (s *Store) FindPolicyRevisionByID(ctx context.Context, id uuid.UUID) (domain.PolicyRevision, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, certificate_id, version, schema_version, mode, route_cidrs, dns_servers,
			bypass_dhcp, inherited, source, canonical_digest, created_by, created_at, applied_at, result
		FROM routing_policy_revisions WHERE id = $1`, id)
	var revision domain.PolicyRevision
	var routes, dns []byte
	var mode, source string
	if err := row.Scan(&revision.ID, &revision.CertificateID, &revision.Version, &revision.SchemaVersion,
		&mode, &routes, &dns, &revision.BypassDHCP, &revision.Inherited, &source,
		&revision.CanonicalDigest, &revision.CreatedBy, &revision.CreatedAt, &revision.AppliedAt, &revision.Result); err != nil {
		return domain.PolicyRevision{}, err
	}
	revision.Mode = domain.PolicyMode(mode)
	revision.Source = domain.PolicySource(source)
	_ = json.Unmarshal(routes, &revision.RouteCIDRs)
	_ = json.Unmarshal(dns, &revision.DNSServers)
	return revision, nil
}

// FindCertificate returns one certificate record by ID.
func (s *Store) FindCertificate(ctx context.Context, id uuid.UUID) (domain.CertificateVersion, error) {
	var cert domain.CertificateVersion
	var state string
	var metadata []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, certificate_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_at, renewed_from_id, revoked_at, issued_policy_revision_id, config_ready, operation_id, metadata
		FROM certificate_versions WHERE id = $1`, id).Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial,
		&cert.Fingerprint, &state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt,
		&cert.RenewedFromID, &cert.RevokedAt, &cert.IssuedPolicyRevisionID,
		&cert.ConfigReady, &cert.OperationID, &metadata)
	if err != nil {
		return domain.CertificateVersion{}, err
	}
	cert.State = domain.CertificateState(state)
	_ = metadata
	return cert, nil
}
