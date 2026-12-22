package store

import (
	"context"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

// MarkCertificateRevoked marks the newest certificate for a common name as
// revoked and clears the device config-ready flag.
func (s *Store) MarkCertificateRevoked(ctx context.Context, cn string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = 'revoked', revoked_at = now(), config_ready = false
		WHERE id = (
			SELECT id FROM certificates WHERE common_name = $1
			ORDER BY issued_at DESC LIMIT 1
		)`, cn)
	if err != nil {
		return err
	}
	// A revoked certificate must never keep a usable second factor: disable
	// the VPN credential for the owning device in the same step.
	_, err = s.DB.ExecContext(ctx, `
		UPDATE device_vpn_credentials SET enabled = false, updated_at = now()
		WHERE device_id = (SELECT device_id FROM certificates WHERE common_name = $1
			ORDER BY issued_at DESC LIMIT 1)`, cn)
	if err != nil {
		return err
	}
	// The device itself must be disabled as well: the portal derives its
	// status from the latest certificate row, and a still-active device row
	// would otherwise keep offering downloads and password changes for a
	// certificate that is no longer usable.
	_, err = s.DB.ExecContext(ctx, `
		UPDATE devices SET state = 'disabled', disabled_at = now(), config_ready = false, current_cn = NULL
		WHERE id = (SELECT device_id FROM certificates WHERE common_name = $1
			ORDER BY issued_at DESC LIMIT 1)`, cn)
	return err
}

// MarkCertificateRenewed 续期成功后刷新该 CN 最新证书：状态置为有效、
// 更新到期时间、恢复配置就绪，并清空吊销时间。
func (s *Store) MarkCertificateRenewed(ctx context.Context, cn, serial, fingerprint string, notAfter time.Time) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificates
		SET state = 'valid', not_after = $4, config_ready = true, revoked_at = NULL,
			serial = COALESCE(NULLIF($2, ''), serial),
			fingerprint = COALESCE(NULLIF($3, ''), fingerprint)
		WHERE id = (
			SELECT id FROM certificates WHERE common_name = $1
			ORDER BY issued_at DESC LIMIT 1
		)`, cn, serial, fingerprint, notAfter)
	return err
}

// MarkCertificateExpired marks certificates past their not_after date.
func (s *Store) MarkCertificateExpired(ctx context.Context) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = 'expired'
		WHERE state IN ('valid', 'expiring') AND not_after IS NOT NULL AND not_after < now()`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// MarkCertificateExpiring marks certificates nearing expiry.
func (s *Store) MarkCertificateExpiring(ctx context.Context, days int) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = 'expiring'
		WHERE state = 'valid' AND not_after IS NOT NULL
			AND not_after <= now() + make_interval(days => $1)`, days)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

type ExpiringCertificate struct {
	CommonName string
	NotAfter   time.Time
}

// ListExpiringCertificatesDetailed returns each certificate expiring within
// the configured warning window together with its actual expiry time.
func (s *Store) ListExpiringCertificatesDetailed(ctx context.Context, days int) ([]ExpiringCertificate, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT common_name, not_after FROM certificates
		WHERE state IN ('valid', 'expiring') AND not_after IS NOT NULL
			AND not_after <= now() + make_interval(days => $1)
		ORDER BY not_after`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ExpiringCertificate, 0)
	for rows.Next() {
		var cert ExpiringCertificate
		if err := rows.Scan(&cert.CommonName, &cert.NotAfter); err != nil {
			return nil, err
		}
		result = append(result, cert)
	}
	return result, rows.Err()
}

// ListExpiringCertificates returns certificate names expiring within days.
func (s *Store) ListExpiringCertificates(ctx context.Context, days int) ([]string, error) {
	certs, err := s.ListExpiringCertificatesDetailed(ctx, days)
	if err != nil {
		return nil, err
	}
	result := make([]string, len(certs))
	for i, cert := range certs {
		result[i] = cert.CommonName
	}
	return result, nil
}

// ExpireCertificateForCN records expiry and disables configuration downloads.
func (s *Store) ExpireCertificateForCN(ctx context.Context, cn string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = 'expired', config_ready = false
		WHERE common_name = $1 AND state IN ('valid', 'expiring', 'expired')`, cn)
	return err
}

// FindLatestCertificateByDevice returns the newest certificate issued for a
// device, including already revoked certificates. It is used by lifecycle
// cleanup tasks and delete eligibility checks; deletion itself never revokes.
func (s *Store) FindLatestCertificateByDevice(ctx context.Context, deviceID uuid.UUID) (domain.Certificate, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, device_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_at, renewed_from_id, revoked_at, issued_policy_revision_id, config_ready, operation_id
		FROM certificates WHERE device_id = $1
		ORDER BY issued_at DESC, id DESC LIMIT 1`, deviceID)
	var cert domain.Certificate
	var state string
	if err := row.Scan(&cert.ID, &cert.DeviceID, &cert.CommonName, &cert.Serial, &cert.Fingerprint,
		&state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt, &cert.RenewedFromID,
		&cert.RevokedAt, &cert.IssuedPolicyRevisionID, &cert.ConfigReady, &cert.OperationID); err != nil {
		return domain.Certificate{}, err
	}
	cert.State = domain.CertificateState(state)
	return cert, nil
}

// SoftDeleteDevice hides a device from all operator and portal lists. IP
// allocations are intentionally left untouched: deleting a device must not
// silently release a fixed address that another system may still reference.
func (s *Store) SoftDeleteDevice(ctx context.Context, deviceID uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE devices SET deleted_at = now(), disabled_at = now(), config_ready = false,
			state = 'disabled', current_cn = NULL
		WHERE id = $1 AND deleted_at IS NULL`, deviceID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE device_vpn_credentials SET enabled = false, updated_at = now()
		WHERE device_id = $1`, deviceID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) BeginDeviceDeletion(ctx context.Context, deviceID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE devices SET state = 'disabled', disabled_at = COALESCE(disabled_at, now()), config_ready = false, current_cn = NULL WHERE id = $1 AND deleted_at IS NULL`, deviceID)
	if err != nil {
		return err
	}
	return s.DisableVpnCredentialsForDevice(ctx, deviceID)
}
