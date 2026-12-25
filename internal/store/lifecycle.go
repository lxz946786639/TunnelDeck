package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// QueueCertificateLifecycleOperation serializes lifecycle work by certificate
// identity. A revoke also closes the download/authentication window in the
// same transaction as enqueueing its operation.
func (s *Store) QueueCertificateLifecycleOperation(ctx context.Context, op domain.Operation, key string, actorID *uuid.UUID, input any, certificateID, versionID uuid.UUID, revoke bool) (domain.Operation, bool, error) {
	raw := json.RawMessage("{}")
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return op, false, err
		}
		raw = encoded
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return op, false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", certificateID.String()); err != nil {
		return op, false, err
	}
	var existing uuid.UUID
	if err := tx.QueryRowContext(ctx, "SELECT id FROM operations WHERE idempotency_key=$1", key).Scan(&existing); err == nil {
		if err := tx.Commit(); err != nil {
			return op, false, err
		}
		queued, err := s.FindOperation(ctx, existing)
		if err == nil && (queued.Type != op.Type || queued.TargetType != "certificate" || queued.TargetID == nil || *queued.TargetID != certificateID) {
			return op, false, errors.New("idempotency key belongs to a different operation")
		}
		return queued, true, err
	} else if !errors.Is(err, sql.ErrNoRows) {
		return op, false, err
	}
	var lockedID uuid.UUID
	if err := tx.QueryRowContext(ctx, `SELECT id FROM certificates
		WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, certificateID).Scan(&lockedID); err != nil {
		return op, false, err
	}
	var activeID uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT id FROM operations
		WHERE target_type='certificate' AND target_id=$1
		  AND type IN ('certificate_issue','certificate_migrate_temp','certificate_renew','certificate_rotate','certificate_revoke','certificate_delete')
		  AND state IN ('queued','running','retrying')
		ORDER BY created_at,id LIMIT 1`, certificateID).Scan(&activeID)
	if err == nil {
		return op, false, errors.New("certificate has an active operation")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return op, false, err
	}

	var currentCN string
	var currentState string
	err = tx.QueryRowContext(ctx, `
		SELECT common_name,state FROM certificate_versions
		WHERE id=$1 AND certificate_id=$2
		  AND state IN ('valid','expiring','expired','revoking')
		  AND NOT EXISTS (
			SELECT 1 FROM certificate_versions newer
			WHERE newer.certificate_id=certificate_versions.certificate_id
			  AND (newer.issued_at,newer.id)>(certificate_versions.issued_at,certificate_versions.id)
		  ) FOR UPDATE`, versionID, certificateID).Scan(&currentCN, &currentState)
	if err != nil {
		return op, false, err
	}
	if currentCN == "" {
		return op, false, errors.New("certificate version is no longer current")
	}
	if currentState == "revoking" && !revoke {
		return op, false, errors.New("certificate is already revoking")
	}
	if revoke {
		if _, err := tx.ExecContext(ctx, `UPDATE certificate_versions
			SET state='revoking', config_ready=false
			WHERE id=$1 AND certificate_id=$2`, versionID, certificateID); err != nil {
			return op, false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE certificates
			SET config_ready=false WHERE id=$1 AND deleted_at IS NULL`, certificateID); err != nil {
			return op, false, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE certificate_vpn_credentials
			SET enabled=false, updated_at=now() WHERE certificate_id=$1`, certificateID); err != nil {
			return op, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO operations(id,idempotency_key,type,target_type,target_id,state,actor_id,request_id,input)
		VALUES($1,$2,$3,'certificate',$4,'queued',$5,$6,$7)`, op.ID, key, op.Type, certificateID, actorID, op.RequestID, raw); err != nil {
		return op, false, err
	}
	if err := tx.Commit(); err != nil {
		return op, false, err
	}
	return op, false, nil
}

// MarkCertificateRevoked revokes every still-usable issuance version for a
// common name, then disables its stable access identity and VPN credential.
func (s *Store) MarkCertificateRevoked(ctx context.Context, cn string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE certificate_versions SET state='revoked',revoked_at=now(),config_ready=false
		WHERE common_name=$1 AND state IN ('pending','valid','expiring','expired','revoking')`, cn)
	if err != nil {
		return err
	}
	// A revoked certificate must never keep a usable second factor: disable
	// the VPN credential for the owning certificate in the same step.
	_, err = s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials SET enabled = false, updated_at = now()
		WHERE certificate_id IN (SELECT certificate_id FROM certificate_versions WHERE common_name=$1)`, cn)
	if err != nil {
		return err
	}
	// The certificate itself must be disabled as well: the portal derives its
	// status from the latest certificate row, and a still-active certificate row
	// would otherwise keep offering downloads and password changes for a
	// certificate that is no longer usable.
	_, err = s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = 'disabled', disabled_at = now(), config_ready = false, current_cn = NULL
		WHERE id IN (SELECT certificate_id FROM certificate_versions WHERE common_name=$1)`, cn)
	return err
}

// AppendRenewedCertificate preserves the prior PKI record and appends a new
// current issuance version under the same stable certificate identity.
func (s *Store) AppendRenewedCertificate(ctx context.Context, certificateID, previousID, operationID uuid.UUID, cn, serial, fingerprint string, notAfter time.Time, policyID *uuid.UUID) (domain.CertificateVersion, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return domain.CertificateVersion{}, err
	}
	defer tx.Rollback()
	var actualOwner uuid.UUID
	if err := tx.QueryRowContext(ctx, `SELECT certificate_id FROM certificate_versions v WHERE id=$1 AND common_name=$2 AND state IN ('valid','expiring','expired') AND NOT EXISTS (SELECT 1 FROM certificate_versions newer WHERE newer.certificate_id=v.certificate_id AND (newer.issued_at,newer.id)>(v.issued_at,v.id)) FOR UPDATE`, previousID, cn).Scan(&actualOwner); err != nil {
		return domain.CertificateVersion{}, err
	}
	if actualOwner != certificateID {
		return domain.CertificateVersion{}, errors.New("renewal source version does not belong to certificate")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE certificate_versions SET state='superseded',config_ready=false WHERE id=$1", previousID); err != nil {
		return domain.CertificateVersion{}, err
	}
	var issuedPolicy any
	if policyID != nil {
		issuedPolicy = *policyID
	}
	var cert domain.CertificateVersion
	var state string
	err = tx.QueryRowContext(ctx, `INSERT INTO certificate_versions(id,certificate_id,common_name,serial,fingerprint,state,not_before,not_after,issued_policy_revision_id,operation_id,config_ready,renewed_from_id,metadata)
  SELECT $1,$2,$3,$4,$5,'valid',COALESCE(not_before,now()),$6,$7,$8,true,id,jsonb_build_object('purpose','renew') FROM certificate_versions WHERE id=$9
  RETURNING id,certificate_id,common_name,serial,fingerprint,state,not_before,not_after,issued_at,renewed_from_id,revoked_at,issued_policy_revision_id,config_ready,operation_id`, uuid.New(), certificateID, cn, serial, fingerprint, notAfter, issuedPolicy, operationID, previousID).Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial, &cert.Fingerprint, &state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt, &cert.RenewedFromID, &cert.RevokedAt, &cert.IssuedPolicyRevisionID, &cert.ConfigReady, &cert.OperationID)
	if err != nil {
		return domain.CertificateVersion{}, err
	}
	cert.State = domain.CertificateState(state)
	if _, err := tx.ExecContext(ctx, "UPDATE certificates SET current_cn=$2,state='active',config_ready=true WHERE id=$1", certificateID, cn); err != nil {
		return domain.CertificateVersion{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.CertificateVersion{}, err
	}
	return cert, nil
}

// AppendRenewedTempCertificate preserves the expired PKI record and appends a
// new current version with temporary-certificate metadata.
func (s *Store) AppendRenewedTempCertificate(ctx context.Context, certificateID, previousID, operationID uuid.UUID, cn, serial, fingerprint string, notAfter time.Time, policyID *uuid.UUID, validityHours int) (domain.CertificateVersion, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return domain.CertificateVersion{}, err
	}
	defer tx.Rollback()
	var actualOwner uuid.UUID
	if err := tx.QueryRowContext(ctx, `SELECT certificate_id FROM certificate_versions v WHERE id=$1 AND common_name=$2 AND state IN ('valid','expiring','expired') AND NOT EXISTS (SELECT 1 FROM certificate_versions newer WHERE newer.certificate_id=v.certificate_id AND (newer.issued_at,newer.id)>(v.issued_at,v.id)) FOR UPDATE`, previousID, cn).Scan(&actualOwner); err != nil {
		return domain.CertificateVersion{}, err
	}
	if actualOwner != certificateID {
		return domain.CertificateVersion{}, errors.New("renewal source version does not belong to certificate")
	}
	var certType string
	if err := tx.QueryRowContext(ctx, `SELECT certificate_type FROM certificates WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, certificateID).Scan(&certType); err != nil {
		return domain.CertificateVersion{}, err
	}
	if certType != "temp" {
		return domain.CertificateVersion{}, errors.New("certificate is not a temporary certificate")
	}
	if _, err := tx.ExecContext(ctx, "UPDATE certificate_versions SET state='superseded',config_ready=false WHERE id=$1", previousID); err != nil {
		return domain.CertificateVersion{}, err
	}
	var issuedPolicy any
	if policyID != nil {
		issuedPolicy = *policyID
	}
	var cert domain.CertificateVersion
	var state string
	err = tx.QueryRowContext(ctx, `INSERT INTO certificate_versions(id,certificate_id,common_name,serial,fingerprint,state,not_before,not_after,issued_policy_revision_id,operation_id,config_ready,renewed_from_id,metadata)
  SELECT $1,$2,$3,$4,$5,'valid',COALESCE(not_before,now()),$6,$7,$8,true,id,jsonb_build_object('purpose','renew','certificate_type','temp','validity_hours',$10::int) FROM certificate_versions WHERE id=$9
  RETURNING id,certificate_id,common_name,serial,fingerprint,state,not_before,not_after,issued_at,renewed_from_id,revoked_at,issued_policy_revision_id,config_ready,operation_id`, uuid.New(), certificateID, cn, serial, fingerprint, notAfter, issuedPolicy, operationID, previousID, validityHours).Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial, &cert.Fingerprint, &state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt, &cert.RenewedFromID, &cert.RevokedAt, &cert.IssuedPolicyRevisionID, &cert.ConfigReady, &cert.OperationID)
	if err != nil {
		return domain.CertificateVersion{}, err
	}
	cert.State = domain.CertificateState(state)
	if _, err := tx.ExecContext(ctx, "UPDATE certificates SET current_cn=$2,state='active',config_ready=true WHERE id=$1", certificateID, cn); err != nil {
		return domain.CertificateVersion{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.CertificateVersion{}, err
	}
	return cert, nil
}

// CompleteCertificateRotation atomically publishes a verified replacement
// certificate and retires the previously active issuance versions. Until this
// transaction commits, the replacement remains pending and cannot be downloaded.
func (s *Store) CompleteCertificateRotation(ctx context.Context, certificateID, versionID uuid.UUID, cn string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE certificate_versions SET state='valid',config_ready=true
		WHERE id=$1 AND certificate_id=$2 AND common_name=$3 AND state='pending'`, versionID, certificateID, cn)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return errors.New("replacement certificate version is not pending")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE certificate_versions SET state='superseded',config_ready=false,
		 revoked_at=COALESCE(revoked_at,now()) WHERE certificate_id=$1 AND id<>$2
		 AND state IN ('valid','expiring','expired','revoking')`, certificateID, versionID); err != nil {
		return err
	}
	result, err = tx.ExecContext(ctx, `UPDATE certificates SET current_cn=$2,state='active',config_ready=true,disabled_at=NULL
		WHERE id=$1 AND deleted_at IS NULL`, certificateID, cn)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return errors.New("certificate identity is missing or deleted")
	}
	return tx.Commit()
}

// MarkCertificateExpired marks certificates past their not_after date.
func (s *Store) MarkCertificateExpired(ctx context.Context) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_versions SET state = 'expired'
		WHERE state IN ('valid', 'expiring') AND not_after IS NOT NULL AND not_after < now()`)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// MarkCertificateExpiring marks certificates nearing expiry.
func (s *Store) MarkCertificateExpiring(ctx context.Context, days int) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_versions SET state = 'expiring'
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
		SELECT common_name, not_after FROM certificate_versions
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
		UPDATE certificate_versions SET state = 'expired', config_ready = false
		WHERE common_name = $1 AND state IN ('valid', 'expiring', 'expired')`, cn)
	return err
}

// FindLatestCertificateByCertificateAsset returns the newest certificate issued for a
// certificate, including already revoked certificates. It is used by lifecycle
// cleanup tasks and delete eligibility checks; deletion itself never revokes.
func (s *Store) FindLatestCertificateByCertificateAsset(ctx context.Context, certificateID uuid.UUID) (domain.CertificateVersion, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT id, certificate_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_at, renewed_from_id, revoked_at, issued_policy_revision_id, config_ready, operation_id
		FROM certificate_versions WHERE certificate_id = $1
		ORDER BY issued_at DESC, id DESC LIMIT 1`, certificateID)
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

// SoftDeleteCertificateAsset hides a certificate from all operator and portal lists. IP
// allocations are intentionally left untouched: deleting a certificate must not
// silently release a fixed address that another system may still reference.
func (s *Store) SoftDeleteCertificateAsset(ctx context.Context, certificateID uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE certificates SET deleted_at = now(), disabled_at = now(), config_ready = false,
			state = 'disabled', current_cn = NULL
		WHERE id = $1 AND deleted_at IS NULL`, certificateID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials SET enabled = false, updated_at = now()
		WHERE certificate_id = $1`, certificateID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) BeginCertificateAssetDeletion(ctx context.Context, certificateID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE certificates SET state = 'disabled', disabled_at = COALESCE(disabled_at, now()), config_ready = false, current_cn = NULL WHERE id = $1 AND deleted_at IS NULL`, certificateID)
	if err != nil {
		return err
	}
	return s.DisableVpnCredentialsForCertificateAsset(ctx, certificateID)
}
