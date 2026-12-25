package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// TempCertificateMigrationReason marks the delivery-only request created when a
// legacy temporary certificate is rebuilt under the new naming rule. The
// portal uses the prefix to show a re-download hint until the new one-time
// password is revealed.
const TempCertificateMigrationReason = "临时证书命名规则迁移：证书已按新命名规则重建，请重新下载配置并查看新一次性密码"

const tempCertificateMigrationOperation = "certificate_migrate_temp"

// TempCertificateMigrationInput is the system-only operation payload for a
// legacy temporary certificate rename/rebuild. The new CN and request ID are
// persisted before any asynchronous work so retries use the same identity.
type TempCertificateMigrationInput struct {
	CertificateID uuid.UUID `json:"certificate_id"`
	UserID        uuid.UUID `json:"user_id"`
	OldCommonName string    `json:"old_common_name"`
	NewCommonName string    `json:"new_common_name"`
	RequestID     uuid.UUID `json:"request_id"`
	ValidityHours int       `json:"validity_hours"`
}

// TempCertificateMigrationCompletion is the single transaction that switches a
// legacy temporary certificate asset to its rebuilt identity and credential.
type TempCertificateMigrationCompletion struct {
	CertificateID     uuid.UUID
	UserID            uuid.UUID
	OldCommonName     string
	NewCommonName     string
	NewVersionID      uuid.UUID
	OperationID       uuid.UUID
	Serial            string
	Fingerprint       string
	NotBefore         time.Time
	NotAfter          time.Time
	PolicyID          uuid.UUID
	Policy            domain.RoutingPolicy
	RequestID         uuid.UUID
	PasswordHash      string
	PasswordEncrypted string
	PasswordSource    string
	Metadata          map[string]any
}

type legacyTempCandidate struct {
	CertificateID uuid.UUID
	UserID        uuid.UUID
	Username      string
	OldCommonName string
}

// QueueLegacyTempCertificateMigrations scans eligible legacy temporary
// certificates and queues one idempotent system migration operation per
// certificate. It is intended to run once during API startup under the
// existing startup leadership lock.
func (s *Store) QueueLegacyTempCertificateMigrations(ctx context.Context) (int, error) {
	if s == nil || s.DB == nil {
		return 0, errors.New("certificate store is unavailable")
	}
	settings, err := s.GetSystemSettings(ctx)
	if err != nil {
		return 0, err
	}
	if !settings.TempCertEnabled || len(settings.TempCertAllowedRoutes) == 0 {
		// Do not revive or rotate legacy temporary certificates while the
		// feature is disabled or has no open routes.
		return 0, nil
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.id, c.user_id, u.username, v.common_name
		FROM certificates c
		JOIN users u ON u.id = c.user_id
		JOIN LATERAL (
			SELECT common_name, state
			FROM certificate_versions
			WHERE certificate_id = c.id
			ORDER BY issued_at DESC, id DESC
			LIMIT 1
		) v ON true
		WHERE c.certificate_type = 'temp'
		  AND c.deleted_at IS NULL
		  AND c.state IN ('active', 'expiring')
		  AND u.deleted_at IS NULL
		  AND u.deleted_state IS NULL
		  AND u.state IN ('active', 'first_login', 'expiring')
		  AND (u.valid_until IS NULL OR u.valid_until > now())
		  AND v.state IN ('valid', 'expiring', 'expired')
		  AND v.common_name <> ''`)
	if err != nil {
		return 0, err
	}
	var candidates []legacyTempCandidate
	for rows.Next() {
		var item legacyTempCandidate
		if err := rows.Scan(&item.CertificateID, &item.UserID, &item.Username, &item.OldCommonName); err != nil {
			rows.Close()
			return 0, err
		}
		if domain.IsTempCertificateCommonName(item.OldCommonName) {
			continue
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()

	queued := 0
	var firstErr error
	for _, item := range candidates {
		count, err := s.queueOneLegacyTempMigration(ctx, item, settings.TempCertValidityHours)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("queue temp certificate migration %s: %w", item.CertificateID, err)
			}
			continue
		}
		queued += count
	}
	return queued, firstErr
}

func (s *Store) queueOneLegacyTempMigration(ctx context.Context, item legacyTempCandidate, validityHours int) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var userID uuid.UUID
	var username, userState string
	var validUntil sql.NullTime
	if err := tx.QueryRowContext(ctx, `
		SELECT id, username, state, valid_until
		FROM users
		WHERE id = $1 AND deleted_at IS NULL AND deleted_state IS NULL
		FOR UPDATE`, item.UserID).Scan(&userID, &username, &userState, &validUntil); err != nil {
		return 0, err
	}
	if userState != "active" && userState != "first_login" && userState != "expiring" {
		return 0, nil
	}
	if validUntil.Valid && !validUntil.Time.After(time.Now().UTC()) {
		return 0, nil
	}

	var certID, ownerID uuid.UUID
	var certCN, certState string
	if err := tx.QueryRowContext(ctx, `
		SELECT id, user_id, COALESCE(current_cn, ''), state
		FROM certificates
		WHERE id = $1 AND certificate_type = 'temp' AND deleted_at IS NULL
		FOR UPDATE`, item.CertificateID).Scan(&certID, &ownerID, &certCN, &certState); err != nil {
		return 0, err
	}
	if ownerID != item.UserID || (certState != "active" && certState != "expiring") {
		return 0, nil
	}
	if certCN != item.OldCommonName || domain.IsTempCertificateCommonName(certCN) {
		return 0, nil
	}

	var versionState, versionCN string
	if err := tx.QueryRowContext(ctx, `
		SELECT state, common_name
		FROM certificate_versions
		WHERE certificate_id = $1
		ORDER BY issued_at DESC, id DESC
		LIMIT 1`, certID).Scan(&versionState, &versionCN); err != nil {
		return 0, err
	}
	if versionCN != certCN || !legacyTempVersionState(versionState) {
		return 0, nil
	}

	key := "temp-cert-name-migration:" + certID.String() + ":" + certCN
	var existingID uuid.UUID
	err = tx.QueryRowContext(ctx, "SELECT id FROM operations WHERE idempotency_key=$1", key).Scan(&existingID)
	if err == nil {
		return 0, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	var active bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM operations
			WHERE target_type='certificate' AND target_id=$1
			  AND type IN ('certificate_issue','certificate_renew','certificate_rotate','certificate_revoke','certificate_delete','certificate_migrate_temp')
			  AND state IN ('queued','running','retrying')
		)`, certID).Scan(&active); err != nil {
		return 0, err
	}
	if active {
		return 0, nil
	}

	newCN, err := generateTempCommonNameWhere(ctx, tx, username, func(candidate string) (bool, error) {
		var reserved bool
		err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM operations
				WHERE type = 'certificate_migrate_temp'
				  AND state IN ('queued','running','retrying')
				  AND input->>'new_common_name' = $1
			)`, candidate).Scan(&reserved)
		return reserved, err
	})
	if err != nil {
		return 0, err
	}
	if validityHours < 1 || validityHours > 720 {
		validityHours = 24
	}
	input := TempCertificateMigrationInput{
		CertificateID: certID,
		UserID:        ownerID,
		OldCommonName: certCN,
		NewCommonName: newCN,
		RequestID:     uuid.New(),
		ValidityHours: validityHours,
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return 0, err
	}
	opID := uuid.New()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO operations(id, idempotency_key, type, target_type, target_id, state, actor_id, request_id, input)
		VALUES ($1, $2, $3, 'certificate', $4, 'queued', NULL, $5, $6)`,
		opID, key, tempCertificateMigrationOperation, certID, "temp-cert-migration:"+certID.String(), raw); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return 1, nil
}

func legacyTempVersionState(state string) bool {
	return state == "valid" || state == "expiring" || state == "expired"
}

// CompleteTempCertificateMigration atomically activates the rebuilt certificate
// version, updates the asset identity, replaces the VPN credential, and inserts
// the one-time delivery request. It is idempotent when the new version was
// already committed by this operation.
func (s *Store) CompleteTempCertificateMigration(ctx context.Context, in TempCertificateMigrationCompletion) error {
	if s == nil || s.DB == nil {
		return errors.New("certificate store is unavailable")
	}
	if in.CertificateID == uuid.Nil || in.NewVersionID == uuid.Nil || in.OperationID == uuid.Nil {
		return errors.New("temp certificate migration completion is incomplete")
	}
	if in.RequestID == uuid.Nil || in.PolicyID == uuid.Nil {
		return errors.New("temp certificate migration delivery or policy is missing")
	}
	if strings.TrimSpace(in.NewCommonName) == "" || !domain.IsTempCertificateCommonName(in.NewCommonName) {
		return errors.New("temp certificate migration common name is invalid")
	}
	metadata, err := json.Marshal(in.Metadata)
	if err != nil {
		return err
	}
	policyJSON, err := json.Marshal(in.Policy)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var ownerID uuid.UUID
	var certCN, platform, certType, certState string
	if err := tx.QueryRowContext(ctx, `
		SELECT user_id, COALESCE(current_cn, ''), platform, certificate_type, state
		FROM certificates
		WHERE id = $1 AND deleted_at IS NULL
		FOR UPDATE`, in.CertificateID).Scan(&ownerID, &certCN, &platform, &certType, &certState); err != nil {
		return err
	}
	if certType != "temp" || ownerID != in.UserID {
		return errors.New("temp certificate migration target is invalid")
	}
	if certCN == in.NewCommonName {
		var existing bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM certificate_versions
				WHERE certificate_id = $1 AND operation_id = $2 AND common_name = $3 AND state = 'valid'
			)`, in.CertificateID, in.OperationID, in.NewCommonName).Scan(&existing); err != nil {
			return err
		}
		if existing {
			return tx.Commit()
		}
	}
	if certCN != in.OldCommonName {
		return errors.New("temp certificate migration source identity changed")
	}
	if certState != "active" && certState != "expiring" {
		return errors.New("temp certificate migration target is not active")
	}

	var oldVersionID uuid.UUID
	var oldState string
	if err := tx.QueryRowContext(ctx, `
		SELECT id, state
		FROM certificate_versions
		WHERE certificate_id = $1 AND common_name = $2
		ORDER BY issued_at DESC, id DESC
		LIMIT 1
		FOR UPDATE`, in.CertificateID, in.OldCommonName).Scan(&oldVersionID, &oldState); err != nil {
		return err
	}
	if !legacyTempVersionState(oldState) {
		return errors.New("temp certificate migration source version is not eligible")
	}
	var newCNBusy bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM certificate_versions
			WHERE common_name = $1 AND certificate_id <> $2
			  AND state IN ('valid','expiring','expired')
		)`, in.NewCommonName, in.CertificateID).Scan(&newCNBusy); err != nil {
		return err
	}
	if newCNBusy {
		return errors.New("temp certificate migration common name is already in use")
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE certificate_versions
		SET state = 'superseded', config_ready = false, revoked_at = COALESCE(revoked_at, now())
		WHERE certificate_id = $1 AND id <> $2
		  AND state IN ('valid','expiring','expired','revoking','pending')`, in.CertificateID, in.NewVersionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO certificate_versions(
			id, certificate_id, common_name, serial, fingerprint, state, not_before, not_after,
			issued_policy_revision_id, operation_id, config_ready, renewed_from_id, metadata)
		VALUES ($1, $2, $3, $4, $5, 'valid', $6, $7, $8, $9, true, $10, $11)`,
		in.NewVersionID, in.CertificateID, in.NewCommonName, in.Serial, in.Fingerprint, in.NotBefore, in.NotAfter,
		in.PolicyID, in.OperationID, oldVersionID, metadata); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE certificates
		SET name = $2, current_cn = $2, state = 'active', config_ready = true,
		    disabled_at = NULL, active_routing_policy_revision_id = $3
		WHERE id = $1`, in.CertificateID, in.NewCommonName, in.PolicyID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE routing_policy_revisions
		SET result = 'applied', applied_at = COALESCE(applied_at, now())
		WHERE id = $1`, in.PolicyID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO certificate_vpn_credentials(
			id, certificate_id, username, password_hash, mode, enabled, must_reset,
			initial_password_encrypted, initial_password_source, password_status, password_changed_at,
			failed_attempts, locked_until, updated_at)
		VALUES ($1, $2, $3, $4, 'password', true, false, $5, $6, 'initial', NULL, 0, NULL, now())
		ON CONFLICT (certificate_id) DO UPDATE SET
			username = EXCLUDED.username,
			password_hash = EXCLUDED.password_hash,
			mode = 'password',
			enabled = true,
			must_reset = false,
			initial_password_encrypted = EXCLUDED.initial_password_encrypted,
			initial_password_source = EXCLUDED.initial_password_source,
			password_status = 'initial',
			password_changed_at = NULL,
			failed_attempts = 0,
			locked_until = NULL,
			updated_at = now()`,
		uuid.New(), in.CertificateID, in.NewCommonName, in.PasswordHash,
		in.PasswordEncrypted, in.PasswordSource); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO certificate_requests(
			id, user_id, certificate_id, kind, certificate_type, certificate_name, platform,
			reason, state, reviewed_at, validity_days, policy, vpn_credential_mode,
			vpn_username, credential_delivery_encrypted, credential_delivery_ready, password_revealed_at)
		VALUES ($1, $2, $3, 'quick_temp', 'temp', $4, $5, $6, 'approved', now(), 0, $7, 'auto', $4, $8, true, NULL)`,
		in.RequestID, ownerID, in.CertificateID, in.NewCommonName, platform,
		TempCertificateMigrationReason, policyJSON, in.PasswordEncrypted); err != nil {
		return err
	}
	return tx.Commit()
}
