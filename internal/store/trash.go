package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

type TrashItem struct {
	Type                  string    `json:"type"`
	ID                    uuid.UUID `json:"id"`
	Name                  string    `json:"name"`
	Username              string    `json:"username,omitempty"`
	Owner                 string    `json:"owner,omitempty"`
	DeletedAt             time.Time `json:"deleted_at"`
	State                 string    `json:"state"`
	CertificateState      string    `json:"certificate_state,omitempty"`
	CertificateAssetCount int       `json:"certificate_count,omitempty"`
}

func (s *Store) FindUserAny(ctx context.Context, id uuid.UUID) (domain.User, error) {
	row := s.DB.QueryRowContext(ctx, "SELECT id, username, display_name, source, verified, real_name, role, account_type, state, valid_from, valid_until, temporary, note, must_change_password, created_at, updated_at, onboarding_completed_at, deleted_state IS NOT NULL FROM users WHERE id = $1", id)
	var u domain.User
	var role, state string
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Source, &u.Verified, &u.RealName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt, &u.OnboardingCompletedAt, &u.DeletePending); err != nil {
		return u, err
	}
	u.Role = domain.Role(role)
	u.State = domain.AccountState(state)
	return u, nil
}

func (s *Store) BeginUserDeletion(ctx context.Context, id uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE users SET deleted_state = COALESCE(deleted_state, state), state = 'disabled', updated_at = now() WHERE id=$1 AND deleted_at IS NULL", id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	if _, err = tx.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at=COALESCE(revoked_at,now()) WHERE user_id=$1 AND revoked_at IS NULL", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE certificates SET state='disabled', disabled_at=COALESCE(disabled_at,now()), config_ready=false, current_cn=NULL WHERE user_id=$1 AND deleted_at IS NULL", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE certificate_vpn_credentials SET enabled=false, updated_at=now() WHERE certificate_id IN (SELECT id FROM certificates WHERE user_id=$1 AND deleted_at IS NULL)", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeletedUser(ctx context.Context, id uuid.UUID) (bool, error) {
	var v bool
	err := s.DB.QueryRowContext(ctx, "SELECT deleted_at IS NOT NULL FROM users WHERE id=$1", id).Scan(&v)
	return v, err
}

func (s *Store) HasActiveUserDelete(ctx context.Context, id uuid.UUID) (bool, error) {
	var active bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM operations WHERE type='user_delete' AND target_id=$1 AND NOT (state=ANY($2::text[])))", id, domain.OperationTerminalStates).Scan(&active)
	return active, err
}

// HasActiveUserDisable reports whether a user_disable cleanup task is still
// running for the account. Restore refuses while it runs so the task cannot
// revoke certificates of an account that was just re-enabled.
func (s *Store) HasActiveUserDisable(ctx context.Context, id uuid.UUID) (bool, error) {
	var active bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM operations WHERE type='user_disable' AND target_id=$1 AND NOT (state=ANY($2::text[])))", id, domain.OperationTerminalStates).Scan(&active)
	return active, err
}

// ResetUserCertificatesForReissue marks every non-deleted certificate of a user
// as disabled and clears its current CN and readiness, so the portal shows the
// certificate as unusable and the user must request a reissue after the account
// is restored. VPN credentials are disabled in the same step.
func (s *Store) ResetUserCertificatesForReissue(ctx context.Context, id uuid.UUID) (int, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE certificates SET state='disabled', disabled_at=COALESCE(disabled_at,now()), config_ready=false, current_cn=NULL WHERE user_id=$1 AND deleted_at IS NULL", id)
	if err != nil {
		return 0, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE certificate_vpn_credentials SET enabled=false, updated_at=now() WHERE certificate_id IN (SELECT id FROM certificates WHERE user_id=$1 AND deleted_at IS NULL)", id); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(count), nil
}

func (s *Store) ListTrash(ctx context.Context, limit int) ([]TrashItem, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	out := make([]TrashItem, 0)
	query := `SELECT 'user'::text AS type,u.id,u.display_name AS name,u.username,''::text AS owner,
		u.deleted_at,u.state,
		(SELECT COUNT(*) FROM certificates d WHERE d.user_id=u.id AND d.deleted_at IS NOT NULL AND d.purged_at IS NULL),
		COALESCE((SELECT string_agg(DISTINCT c.state, ',') FROM certificates d JOIN certificate_versions c ON c.certificate_id=d.id WHERE d.user_id=u.id AND d.deleted_at IS NOT NULL), '') AS certificate_state
	FROM users u WHERE u.deleted_at IS NOT NULL AND u.purged_at IS NULL
	UNION ALL
	SELECT 'certificate'::text,d.id,d.name,''::text,COALESCE(u.username,''),d.deleted_at,d.state,0,COALESCE(c.state,'')
	FROM certificates d LEFT JOIN users u ON u.id=d.user_id
	LEFT JOIN LATERAL (SELECT state FROM certificate_versions WHERE certificate_id=d.id ORDER BY issued_at DESC,id DESC LIMIT 1)c ON true
	WHERE d.deleted_at IS NOT NULL AND d.purged_at IS NULL AND (u.id IS NULL OR u.deleted_at IS NULL)
	ORDER BY 6 DESC,2 LIMIT $1`
	rows, err := s.DB.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x TrashItem
		var typ string
		if err := rows.Scan(&typ, &x.ID, &x.Name, &x.Username, &x.Owner, &x.DeletedAt, &x.State, &x.CertificateAssetCount, &x.CertificateState); err != nil {
			return nil, err
		}
		x.Type = typ
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) RestoreTrash(ctx context.Context, typ string, id uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch strings.ToLower(typ) {
	case "certificate":
		res, e := tx.ExecContext(ctx, "UPDATE certificates SET deleted_at=NULL, state='disabled', disabled_at=COALESCE(disabled_at,now()), config_ready=false, current_cn=NULL WHERE id=$1 AND deleted_at IS NOT NULL AND purged_at IS NULL AND (user_id IS NULL OR user_id IN (SELECT id FROM users WHERE deleted_at IS NULL AND purged_at IS NULL))", id)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return sql.ErrNoRows
		}
		if _, err = tx.ExecContext(ctx, "UPDATE certificate_vpn_credentials SET enabled=false,updated_at=now() WHERE certificate_id=$1", id); err != nil {
			return err
		}
	case "user":
		res, e := tx.ExecContext(ctx, "UPDATE users SET deleted_at=NULL,state=COALESCE(NULLIF(deleted_state,''),'disabled'),deleted_state=NULL,updated_at=now() WHERE id=$1 AND deleted_at IS NOT NULL AND purged_at IS NULL", id)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return sql.ErrNoRows
		}
		if _, err = tx.ExecContext(ctx, "UPDATE certificates SET deleted_at=NULL,state='disabled',disabled_at=COALESCE(disabled_at,now()),config_ready=false,current_cn=NULL WHERE user_id=$1 AND deleted_at IS NOT NULL AND purged_at IS NULL", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE certificate_vpn_credentials SET enabled=false,updated_at=now() WHERE certificate_id IN (SELECT id FROM certificates WHERE user_id=$1)", id); err != nil {
			return err
		}
	default:
		return errors.New("invalid trash type")
	}
	return tx.Commit()
}

func (s *Store) PurgeTrash(ctx context.Context, typ string, id uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if typ == "user" {
		res, e := tx.ExecContext(ctx, "UPDATE users SET username='deleted-'||id::text, display_name='', real_name='', source='manual', verified=false, note='', password_hash='', must_change_password=true, failed_login_count=0, locked_until=NULL, last_login_at=NULL, password_changed_at=NULL, valid_from=NULL, valid_until=NULL, deleted_state=NULL, state='disabled', role='user', account_type='long', temporary=false, purged_at=now(), deleted_at=COALESCE(deleted_at,now()) WHERE id=$1 AND deleted_at IS NOT NULL AND purged_at IS NULL", id)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return sql.ErrNoRows
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM certificate_requests WHERE user_id=$1", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM user_verification_requests WHERE user_id=$1", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM client_package_events WHERE user_id=$1", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM auth_sessions WHERE user_id=$1", id); err != nil {
			return err
		}
		for _, q := range []string{
			"DELETE FROM alerts WHERE target_type='user' AND target_id=$1",
			"DELETE FROM notification_user_states WHERE user_id=$1",
			"UPDATE alerts SET acknowledged_by=NULL WHERE acknowledged_by=$1",
			"UPDATE alerts SET resolved_by=NULL WHERE resolved_by=$1",
			"UPDATE certificate_requests SET reviewed_by=NULL WHERE reviewed_by=$1",
			"UPDATE user_verification_requests SET reviewed_by=NULL WHERE reviewed_by=$1",
			"UPDATE routing_policy_revisions SET created_by=NULL WHERE created_by=$1",
			"UPDATE server_config_revisions SET created_by=NULL WHERE created_by=$1",
			"UPDATE network_config_revisions SET created_by=NULL WHERE created_by=$1",
			"UPDATE backup_records SET created_by=NULL WHERE created_by=$1",
			"UPDATE system_settings SET updated_by=NULL WHERE updated_by=$1",
		} {
			if _, err = tx.ExecContext(ctx, q, id); err != nil {
				return err
			}
		}
		rows, e := tx.QueryContext(ctx, "SELECT id FROM certificates WHERE user_id=$1", id)
		if e != nil {
			return e
		}
		var certificates []uuid.UUID
		for rows.Next() {
			var did uuid.UUID
			if e = rows.Scan(&did); e != nil {
				rows.Close()
				return e
			}
			certificates = append(certificates, did)
		}
		if e = rows.Err(); e != nil {
			rows.Close()
			return e
		}
		rows.Close()
		for _, did := range certificates {
			if err = purgeCertificateAssetTx(ctx, tx, did); err != nil {
				return err
			}
		}
		return tx.Commit()
	}
	if typ != "certificate" {
		return errors.New("invalid trash type")
	}
	var lockedID uuid.UUID
	if err = tx.QueryRowContext(ctx, "SELECT id FROM certificates WHERE id=$1 AND deleted_at IS NOT NULL AND purged_at IS NULL AND (user_id IS NULL OR user_id IN (SELECT id FROM users WHERE deleted_at IS NULL AND purged_at IS NULL)) FOR UPDATE", id).Scan(&lockedID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sql.ErrNoRows
		}
		return err
	}
	if lockedID != id {
		return sql.ErrNoRows
	}
	if err = purgeCertificateAssetTx(ctx, tx, id); err != nil {
		return err
	}
	return tx.Commit()
}

func purgeCertificateAssetTx(ctx context.Context, tx *sql.Tx, id uuid.UUID) error {
	queries := []string{
		"DELETE FROM alerts WHERE target_type='certificate' AND target_id=$1",
		"DELETE FROM certificate_requests WHERE certificate_id=$1",
		"DELETE FROM ip_allocations WHERE certificate_id=$1",
		"UPDATE certificate_versions SET issued_policy_revision_id=NULL WHERE issued_policy_revision_id IN (SELECT id FROM routing_policy_revisions WHERE certificate_id=$1)",
		"UPDATE certificate_versions SET issued_policy_revision_id=NULL, common_name='deleted-'||id::text, fingerprint='', metadata='{}'::jsonb WHERE certificate_id=$1",
		"UPDATE certificates SET active_routing_policy_revision_id=NULL WHERE id=$1",
		"DELETE FROM routing_policy_revisions WHERE certificate_id=$1",
		"DELETE FROM certificate_vpn_credentials WHERE certificate_id=$1",
		"DELETE FROM traffic_samples WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id=$1)",
		"DELETE FROM connection_events WHERE session_id IN (SELECT id FROM vpn_sessions WHERE certificate_id=$1)",
		"DELETE FROM vpn_sessions WHERE certificate_id=$1",
		"UPDATE certificates SET user_id=NULL,name='',platform='other',note='',current_cn=NULL,state='deleted',config_ready=false,purged_at=now() WHERE id=$1",
	}
	for _, q := range queries {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListUserCertificateIDs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id FROM certificates WHERE user_id=$1 AND deleted_at IS NULL ORDER BY id", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) ListCertificateAssetCertificatesForDeletion(ctx context.Context, certificateID uuid.UUID) ([]domain.CertificateVersion, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,certificate_id,common_name,serial,fingerprint,state,not_before,not_after,issued_at,renewed_from_id,revoked_at,issued_policy_revision_id,config_ready,operation_id,metadata FROM certificate_versions WHERE certificate_id=$1 ORDER BY issued_at,id", certificateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []domain.CertificateVersion
	for rows.Next() {
		var c domain.CertificateVersion
		var state string
		var metadata []byte
		if err := rows.Scan(&c.ID, &c.CertificateID, &c.CommonName, &c.Serial, &c.Fingerprint, &state, &c.NotBefore, &c.NotAfter, &c.IssuedAt, &c.RenewedFromID, &c.RevokedAt, &c.IssuedPolicyRevisionID, &c.ConfigReady, &c.OperationID, &metadata); err != nil {
			return nil, err
		}
		c.State = domain.CertificateState(state)
		result = append(result, c)
	}
	return result, rows.Err()
}

func (s *Store) MarkCertificateRevokedByID(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE certificate_versions SET state='revoked',revoked_at=COALESCE(revoked_at,now()),config_ready=false WHERE id=$1", id)
	return err
}

func (s *Store) MarkCertificatesRevokedByCN(ctx context.Context, cn string, actorID *uuid.UUID, certificateID uuid.UUID, requestID string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "UPDATE certificate_versions SET state='revoked',revoked_at=COALESCE(revoked_at,now()),config_ready=false WHERE common_name=$1 AND state IN ('valid','expiring','revoking')", cn); err != nil {
		return err
	}
	diff, _ := json.Marshal(map[string]any{"common_name": cn, "reason": "delete"})
	if _, err = tx.ExecContext(ctx, "INSERT INTO audit_events(id,actor_id,action,target_type,target_id,request_id,source,result,diff) VALUES($1,$2,'certificate.revoked','certificate',$3,$4,'orchestrator','succeeded',$5)", uuid.New(), actorID, certificateID, requestID, diff); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishCertificateAssetDeletion(ctx context.Context, id uuid.UUID) error {
	return s.SoftDeleteCertificateAsset(ctx, id)
}

func (s *Store) FinishUserDeletion(ctx context.Context, id uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE users SET deleted_at=COALESCE(deleted_at,now()),state='disabled',updated_at=now() WHERE id=$1 AND purged_at IS NULL", id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	if _, err = tx.ExecContext(ctx, "UPDATE certificates SET deleted_at=COALESCE(deleted_at,now()),state='disabled',disabled_at=COALESCE(disabled_at,now()),config_ready=false,current_cn=NULL WHERE user_id=$1 AND purged_at IS NULL", id); err != nil {
		return err
	}
	return tx.Commit()
}
