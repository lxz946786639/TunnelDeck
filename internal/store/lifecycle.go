package store

import (
	"context"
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

// ListExpiringCertificates returns certificates expiring within the given days.
func (s *Store) ListExpiringCertificates(ctx context.Context, days int) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT common_name FROM certificates
		WHERE state IN ('valid', 'expiring') AND not_after IS NOT NULL
			AND not_after <= now() + make_interval(days => $1)
		ORDER BY not_after`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]string, 0)
	for rows.Next() {
		var cn string
		if err := rows.Scan(&cn); err != nil {
			return nil, err
		}
		result = append(result, cn)
	}
	return result, rows.Err()
}

// ExpireCertificateForCN records expiry and disables configuration downloads.
func (s *Store) ExpireCertificateForCN(ctx context.Context, cn string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = 'expired', config_ready = false
		WHERE common_name = $1 AND state IN ('valid', 'expiring', 'expired')`, cn)
	return err
}
