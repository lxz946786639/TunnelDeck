package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

// CreateCertificateAssetForOperation creates the stable certificate record
// once per issuance operation. The operation id makes worker retries safe, and
// a new-application link is committed in the same transaction as the record.
func (s *Store) CreateCertificateAssetForOperation(ctx context.Context, asset domain.CertificateAsset, operationID uuid.UUID, requestID *uuid.UUID) (domain.CertificateAsset, error) {
	if operationID == uuid.Nil || asset.ID == uuid.Nil {
		return domain.CertificateAsset{}, errors.New("operation and certificate ids are required")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return domain.CertificateAsset{}, err
	}
	defer tx.Rollback()

	if requestID != nil {
		var linkedID sql.NullString
		var requestState string
		if err := tx.QueryRowContext(ctx, "SELECT certificate_id::text, state FROM certificate_requests WHERE id = $1 FOR UPDATE", *requestID).Scan(&linkedID, &requestState); err != nil {
			return domain.CertificateAsset{}, err
		}
		if requestState != "approved" {
			return domain.CertificateAsset{}, errors.New("certificate request is not approved")
		}
		if linkedID.Valid {
			id, err := uuid.Parse(linkedID.String)
			if err != nil {
				return domain.CertificateAsset{}, err
			}
			if err := tx.Commit(); err != nil {
				return domain.CertificateAsset{}, err
			}
			return s.FindCertificateAsset(ctx, id)
		}
	}

	var existingID uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT id FROM certificates WHERE creation_operation_id = $1", operationID).Scan(&existingID); err == nil {
		if err := tx.Commit(); err != nil {
			return domain.CertificateAsset{}, err
		}
		return s.FindCertificateAsset(ctx, existingID)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.CertificateAsset{}, err
	}

	if asset.UserID != nil {
		var lockedUser uuid.UUID
		if err := tx.QueryRowContext(ctx, "SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL AND deleted_state IS NULL FOR UPDATE", *asset.UserID).Scan(&lockedUser); err != nil {
			return domain.CertificateAsset{}, err
		}
		var used int
		query := "SELECT (SELECT COUNT(*) FROM certificates WHERE user_id = $1 AND deleted_at IS NULL AND state IN ('pending','active','expiring')) + " +
			"(SELECT COUNT(*) FROM certificate_requests WHERE user_id = $1 AND kind = 'new_certificate' AND state = 'pending')"
		if err := tx.QueryRowContext(ctx, query, *asset.UserID).Scan(&used); err != nil {
			return domain.CertificateAsset{}, err
		}
		if used >= s.SystemSettingsValue().CertificateAssetLimitPerUser {
			return domain.CertificateAsset{}, errors.New("certificate quota exceeded")
		}
	}

	query := "INSERT INTO certificates(id, user_id, name, platform, current_cn, state, note, device_description, config_ready, creation_operation_id) " +
		"VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8,$9,$10) ON CONFLICT (creation_operation_id) DO NOTHING"
	if _, err := tx.ExecContext(ctx, query, asset.ID, asset.UserID, asset.Name, asset.Platform, asset.CurrentCN, asset.State, asset.Note, asset.DeviceDescription, asset.ConfigReady, operationID); err != nil {
		return domain.CertificateAsset{}, err
	}
	if err := tx.QueryRowContext(ctx, "SELECT id FROM certificates WHERE creation_operation_id = $1", operationID).Scan(&existingID); err != nil {
		return domain.CertificateAsset{}, err
	}
	if requestID != nil {
		result, err := tx.ExecContext(ctx, "UPDATE certificate_requests SET certificate_id = $2 WHERE id = $1 AND state = 'approved' AND (certificate_id IS NULL OR certificate_id = $2)", *requestID, existingID)
		if err != nil {
			return domain.CertificateAsset{}, err
		}
		if affected, err := result.RowsAffected(); err == nil && affected == 0 {
			return domain.CertificateAsset{}, errors.New("certificate request was linked to another certificate")
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.CertificateAsset{}, err
	}
	return s.FindCertificateAsset(ctx, existingID)
}
