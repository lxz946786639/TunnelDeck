package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

// DeviceRequest mirrors one row of the device_requests table.
type DeviceRequest struct {
	ID         uuid.UUID  `json:"id"`
	UserID     uuid.UUID  `json:"user_id"`
	DeviceID   *uuid.UUID `json:"device_id,omitempty"`
	Kind       string     `json:"kind"`
	DeviceName string     `json:"device_name"`
	Platform   string     `json:"platform"`
	Reason     string     `json:"reason"`
	State      string     `json:"state"`
	ReviewedBy *uuid.UUID `json:"reviewed_by,omitempty"`
	ReviewedAt *time.Time `json:"reviewed_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	// VpnUsername is the non-secret VPN login name delivered to the applicant.
	VpnUsername       string               `json:"vpn_username,omitempty"`
	ValidityDays      int                  `json:"validity_days,omitempty"`
	FixedIP           string               `json:"fixed_ip,omitempty"`
	Policy            domain.RoutingPolicy `json:"policy,omitempty"`
	VpnCredentialMode string               `json:"vpn_credential_mode,omitempty"`
	// RequestedRouteCIDRs and RequestedFixedIP are the applicant's original
	// access requirements. Approval only changes the final FixedIP/Policy.
	RequestedRouteCIDRs   []string `json:"requested_route_cidrs,omitempty"`
	RequestedFixedIP      string   `json:"requested_fixed_ip,omitempty"`
	CoverageExceptionNote string   `json:"coverage_exception_note,omitempty"`
	// VpnPasswordEncrypted is the applicant's manually chosen password. The
	// ciphertext survives approval and is never returned by a normal API.
	VpnPasswordEncrypted string `json:"-"`
	// CredentialDeliveryCipher is the encrypted one-time password revealed
	// after a successful issue. It is separate from the applicant's value.
	CredentialDeliveryCipher string     `json:"-"`
	PasswordRevealedAt       *time.Time `json:"password_revealed_at,omitempty"`
	CredentialDeliveryReady  bool       `json:"credential_delivery_ready,omitempty"`
	// DisplayState is the server-derived portal display state. It is not a
	// database column; handlers fill it before serializing.
	DisplayState string `json:"display_state,omitempty"`
}

// CreateDeviceRequest stores a portal-submitted device request.
func (s *Store) CreateDeviceRequest(ctx context.Context, req DeviceRequest) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO device_requests(id, user_id, device_id, kind, device_name, platform, reason, state,
			validity_days, fixed_ip, policy, vpn_credential_mode, vpn_password_encrypted,
			requested_route_cidrs, requested_fixed_ip, coverage_exception_note)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'pending',$8,$9,$10,$11,$12,$13,$14,$15)`,
		req.ID, req.UserID, req.DeviceID, req.Kind, req.DeviceName, req.Platform, req.Reason,
		req.ValidityDays, req.FixedIP, stringPolicy(req.Policy), req.VpnCredentialMode, req.VpnPasswordEncrypted,
		jsonStringListBytes(req.RequestedRouteCIDRs), jsonStringBytes(req.RequestedFixedIP), jsonStringBytes(req.CoverageExceptionNote))
	return err
}

// CreateDeviceWithRequest creates a real pending device and its pending request
// in one transaction. A request-insert failure rolls the device back, while a
// successful request makes the device immediately visible in both device lists.
func (s *Store) CreateDeviceWithRequest(ctx context.Context, device domain.Device, req DeviceRequest) error {
	if device.ID == uuid.Nil || req.DeviceID != nil && *req.DeviceID != device.ID {
		return errors.New("device and request identity mismatch")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if device.UserID != nil {
		if _, err := tx.ExecContext(ctx, "SELECT id FROM users WHERE id = $1 FOR UPDATE", *device.UserID); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM devices WHERE user_id = $1 AND deleted_at IS NULL", *device.UserID).Scan(&count); err != nil {
			return err
		}
		limit := s.SystemSettingsValue().DeviceLimitPerUser
		if count >= limit {
			return errors.New("device quota exceeded")
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO devices(id, user_id, name, platform, current_cn, state, note, config_ready) VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8)", device.ID, device.UserID, device.Name, device.Platform, device.CurrentCN, device.State, device.Note, device.ConfigReady); err != nil {
		return err
	}
	req.DeviceID = &device.ID
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO device_requests(id, user_id, device_id, kind, device_name, platform, reason, state,
			validity_days, fixed_ip, policy, vpn_credential_mode, vpn_password_encrypted,
			requested_route_cidrs, requested_fixed_ip, coverage_exception_note)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'pending',$8,$9,$10,$11,$12,$13,$14,$15)`,
		req.ID, req.UserID, req.DeviceID, req.Kind, req.DeviceName, req.Platform, req.Reason,
		req.ValidityDays, req.FixedIP, stringPolicy(req.Policy), req.VpnCredentialMode, req.VpnPasswordEncrypted,
		jsonStringListBytes(req.RequestedRouteCIDRs), jsonStringBytes(req.RequestedFixedIP), jsonStringBytes(req.CoverageExceptionNote)); err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateDeviceRequestReview atomically records the review, synchronizes the
// display metadata of the real pending device created with the request, and
// marks a rejected never-issued device as rejected. Approved requests leave
// their active lifecycle to the existing issuance flow.
func (s *Store) UpdateDeviceRequestReview(ctx context.Context, req DeviceRequest, state string, reviewerID uuid.UUID) error {
	if state != "approved" && state != "rejected" {
		return errors.New("invalid device request state")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE device_requests
		SET state = $2, reviewed_by = $3, reviewed_at = now(),
			device_name = $4, platform = $5, reason = $6,
			validity_days = $7, fixed_ip = $8, policy = $9,
			coverage_exception_note = $10
		WHERE id = $1 AND state = 'pending'
			AND user_id IN (SELECT id FROM users WHERE deleted_at IS NULL)
			AND (device_id IS NULL OR device_id IN (SELECT id FROM devices WHERE deleted_at IS NULL))`,
		req.ID, state, reviewerID, req.DeviceName, req.Platform, req.Reason,
		req.ValidityDays, req.FixedIP, stringPolicy(req.Policy), req.CoverageExceptionNote)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	if req.DeviceID != nil {
		if _, err := tx.ExecContext(ctx, `
			UPDATE devices
			SET name = $2, platform = $3
			WHERE id = $1 AND deleted_at IS NULL`,
			*req.DeviceID, req.DeviceName, req.Platform); err != nil {
			return err
		}
	}
	if state == "rejected" && req.DeviceID != nil {
		var certificateCount int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM certificates WHERE device_id = $1", *req.DeviceID).Scan(&certificateCount); err != nil {
			return err
		}
		if certificateCount == 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE devices SET state = 'rejected', disabled_at = now(), config_ready = false WHERE id = $1 AND state = 'pending' AND deleted_at IS NULL", *req.DeviceID); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

const deviceRequestColumns = `id, user_id, device_id, kind, device_name, platform, reason, state,
	reviewed_by, reviewed_at, created_at, validity_days, fixed_ip, policy, vpn_credential_mode,
	vpn_username, vpn_password_encrypted, credential_delivery_encrypted, password_revealed_at, credential_delivery_ready,
	requested_route_cidrs, requested_fixed_ip, coverage_exception_note`

func scanDeviceRequest(scanner interface{ Scan(...any) error }) (DeviceRequest, error) {
	var req DeviceRequest
	var policyJSON string
	var requestedRoutes, requestedFixedIP, exceptionNote []byte
	err := scanner.Scan(&req.ID, &req.UserID, &req.DeviceID, &req.Kind, &req.DeviceName, &req.Platform, &req.Reason, &req.State,
		&req.ReviewedBy, &req.ReviewedAt, &req.CreatedAt, &req.ValidityDays, &req.FixedIP, &policyJSON, &req.VpnCredentialMode,
		&req.VpnUsername, &req.VpnPasswordEncrypted, &req.CredentialDeliveryCipher, &req.PasswordRevealedAt, &req.CredentialDeliveryReady,
		&requestedRoutes, &requestedFixedIP, &exceptionNote)
	if err == nil && policyJSON != "" && policyJSON != "{}" {
		_ = json.Unmarshal([]byte(policyJSON), &req.Policy)
	}
	if err == nil {
		req.RequestedRouteCIDRs = jsonStringList(requestedRoutes)
		req.RequestedFixedIP = jsonString(requestedFixedIP)
		req.CoverageExceptionNote = jsonString(exceptionNote)
	}
	return req, err
}

// ListDeviceRequests returns requests, newest first. A nil userID lists all
// requests for the administrator console.
func (s *Store) ListDeviceRequests(ctx context.Context, userID *uuid.UUID, limit int) ([]DeviceRequest, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := "SELECT " + deviceRequestColumns + " FROM device_requests WHERE user_id IN (SELECT id FROM users WHERE deleted_at IS NULL AND deleted_state IS NULL) AND (device_id IS NULL OR device_id IN (SELECT id FROM devices WHERE deleted_at IS NULL))"
	args := make([]any, 0, 2)
	if userID != nil {
		query += " AND user_id = $1"
		args = append(args, *userID)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]DeviceRequest, 0)
	for rows.Next() {
		req, err := scanDeviceRequest(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, req)
	}
	return result, rows.Err()
}

// UpdateDeviceRequestState changes only a pending request to approved/rejected.
func (s *Store) UpdateDeviceRequestState(ctx context.Context, id uuid.UUID, state string, reviewerID uuid.UUID) error {
	if state != "approved" && state != "rejected" {
		return errors.New("invalid device request state")
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE device_requests SET state = $2, reviewed_by = $3, reviewed_at = now() WHERE id = $1 AND state = 'pending'`, id, state, reviewerID)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ReviewDeviceRequest stores the administrator-approved final configuration.
// Password fields and the applicant's original requirements are immutable.
func (s *Store) ReviewDeviceRequest(ctx context.Context, req DeviceRequest, state string, reviewerID uuid.UUID) error {
	if state != "approved" && state != "rejected" {
		return errors.New("invalid device request state")
	}
	result, err := s.DB.ExecContext(ctx, `
		UPDATE device_requests
		SET state = $2, reviewed_by = $3, reviewed_at = now(),
			device_name = $4, platform = $5, reason = $6,
			validity_days = $7, fixed_ip = $8, policy = $9,
			coverage_exception_note = $10
		WHERE id = $1 AND state = 'pending'`,
		req.ID, state, reviewerID, req.DeviceName, req.Platform, req.Reason,
		req.ValidityDays, req.FixedIP, stringPolicy(req.Policy), req.CoverageExceptionNote)
	if err != nil {
		return err
	}
	if affected, err := result.RowsAffected(); err == nil && affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ListUserSessions returns sessions for devices owned by a user.
func (s *Store) ListUserSessions(ctx context.Context, userID uuid.UUID, limit int) ([]VPNSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT s.id, s.device_id, s.certificate_id, s.server_epoch, s.connection_id, s.common_name,
		       COALESCE(s.source_ip::text, ''), COALESCE(s.vpn_ip::text, ''), s.started_at, s.ended_at, s.last_sampled_at,
		       s.bytes_in, s.bytes_out, COALESCE(s.end_reason, ''), s.source, s.confidence
		FROM vpn_sessions s
		JOIN devices d ON d.id = s.device_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		ORDER BY COALESCE(s.started_at, s.last_sampled_at) DESC, s.id DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanSessions(rows)
}

// RenameOwnedDevice updates only the display name of an owned device.
func (s *Store) RenameOwnedDevice(ctx context.Context, userID, deviceID uuid.UUID, name string) error {
	result, err := s.DB.ExecContext(ctx, `UPDATE devices SET name = $3 WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`, deviceID, userID, name)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// FindOwnedDevice returns a device only when it belongs to the user.
func (s *Store) FindOwnedDevice(ctx context.Context, userID, deviceID uuid.UUID) (domain.Device, error) {
	var d domain.Device
	var state string
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, user_id, name, platform, COALESCE(current_cn,''), state, note, config_ready, last_seen_at, created_at, active_routing_policy_revision_id
		FROM devices WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL`, deviceID, userID).
		Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CurrentCN, &state, &d.Note, &d.ConfigReady, &d.LastSeenAt, &d.CreatedAt, &d.PolicyRevision)
	if err != nil {
		return domain.Device{}, err
	}
	d.State = domain.DeviceState(state)
	if err := s.attachLatestCertificateBrief(ctx, &d); err != nil {
		return domain.Device{}, err
	}
	return d, nil
}

// ListDeviceCertStatuses derives the portal certificate status for every device
// in one query batch. It reuses the latest-certificate projection already
// attached to each device row and queries live operations plus the latest
// issuance task state for devices that still need the "issuing" or
// "issue failed" determination.
func (s *Store) ListDeviceCertStatuses(ctx context.Context, devices []domain.Device) (map[uuid.UUID]domain.DevicePortalStatus, error) {
	result := make(map[uuid.UUID]domain.DevicePortalStatus, len(devices))
	for _, device := range devices {
		ops, err := s.ListActiveDeviceOperations(ctx, device.ID, 50)
		if err != nil {
			return nil, err
		}
		issueState, err := s.LatestDeviceIssueOperationState(ctx, device.ID)
		if err != nil {
			return nil, err
		}
		result[device.ID] = DeriveDeviceCertStatus(device, ops, issueState)
	}
	return result, nil
}

// FindDeviceRequest returns one device request by id, including the encrypted
// credential columns needed by the approval and reveal flows.
func (s *Store) FindDeviceRequest(ctx context.Context, id uuid.UUID) (DeviceRequest, error) {
	return scanDeviceRequest(s.DB.QueryRowContext(ctx, `SELECT `+deviceRequestColumns+` FROM device_requests WHERE id = $1`, id))
}

// FindPendingRevealRequest returns the approved request for a device whose
// one-time password has not been delivered yet.
func (s *Store) FindPendingRevealRequest(ctx context.Context, deviceID uuid.UUID) (DeviceRequest, error) {
	return scanDeviceRequest(s.DB.QueryRowContext(ctx, `
		SELECT `+deviceRequestColumns+`
		FROM device_requests
		WHERE device_id = $1 AND state = 'approved'
		  AND password_revealed_at IS NULL AND vpn_username = ''
		ORDER BY reviewed_at DESC LIMIT 1`, deviceID))
}

// SetRequestDeviceID links an approved request to the device created or
// selected for it during auto-issuance.
func (s *Store) SetRequestDeviceID(ctx context.Context, id, deviceID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE device_requests SET device_id = $2 WHERE id = $1`, id, deviceID)
	return err
}

// SetRequestVpnCredential stores the encrypted one-time delivery payload.
func (s *Store) SetRequestVpnCredential(ctx context.Context, id uuid.UUID, username, passwordCipher string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE device_requests
		SET vpn_username = $2, credential_delivery_encrypted = $3,
			credential_delivery_ready = true, password_revealed_at = NULL
		WHERE id = $1`, id, username, passwordCipher)
	return err
}

// SetRequestVpnCredentialUsername updates only the username when the password
// ciphertext is already stored on the request.
func (s *Store) SetRequestVpnCredentialUsername(ctx context.Context, id uuid.UUID, username string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE device_requests SET vpn_username = $2 WHERE id = $1`, id, username)
	return err
}

// RevealRequestPassword atomically delivers the one-time password: only the
// first caller that finds an unrevealed, ready ciphertext receives it.
func (s *Store) RevealRequestPassword(ctx context.Context, id uuid.UUID) (string, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var ciphertext string
	err = tx.QueryRowContext(ctx, `
		SELECT credential_delivery_encrypted
		FROM device_requests
		WHERE id = $1 AND credential_delivery_ready = true
		  AND password_revealed_at IS NULL AND credential_delivery_encrypted <> ''
		FOR UPDATE`, id).Scan(&ciphertext)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE device_requests
		SET password_revealed_at = now(), credential_delivery_encrypted = '',
			credential_delivery_ready = false
		WHERE id = $1`, id); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return ciphertext, nil
}

// FindOperationsByIdempotencyKeys returns the state of every operation whose
// idempotency key is in the given set, keyed by the key itself. It lets portal
// handlers resolve one issuance task per request without N queries.
func (s *Store) FindOperationsByIdempotencyKeys(ctx context.Context, keys []string) (map[string]string, error) {
	result := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return result, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT idempotency_key, state FROM operations WHERE idempotency_key = ANY($1)`, keys)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, state string
		if err := rows.Scan(&key, &state); err != nil {
			return nil, err
		}
		result[key] = state
	}
	return result, rows.Err()
}

// FindLatestDeviceRequestIssueOperationStates returns the state of the newest
// certificate_issue operation linked to each request through its frozen input
// (input->>'request_id'), keyed by the request id as a string. The approval-
// time auto issuance and a manual re-issue from the device list both link the
// same way, so the result is the newest issuance task for the request.
func (s *Store) FindLatestDeviceRequestIssueOperationStates(ctx context.Context, requestIDs []uuid.UUID) (map[string]string, error) {
	result := make(map[string]string, len(requestIDs))
	if len(requestIDs) == 0 {
		return result, nil
	}
	ids := make([]string, 0, len(requestIDs))
	for _, id := range requestIDs {
		ids = append(ids, id.String())
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT ON (input->>'request_id') input->>'request_id', state
		FROM operations
		WHERE type = 'certificate_issue'
		  AND input->>'request_id' = ANY($1::text[])
		ORDER BY input->>'request_id', created_at DESC, id DESC`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, state string
		if err := rows.Scan(&id, &state); err != nil {
			return nil, err
		}
		result[id] = state
	}
	return result, rows.Err()
}

// ListDeviceRequestAuditEvents returns every audit event recorded for one
// device request, oldest first. The caller must have verified ownership.
func (s *Store) ListDeviceRequestAuditEvents(ctx context.Context, requestID uuid.UUID) ([]AuditEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT e.id, e.actor_id, COALESCE(u.username, ''), e.action, e.target_type, e.target_id,
		       e.request_id, e.source, e.result, e.diff, e.created_at
		FROM audit_events e LEFT JOIN users u ON u.id = e.actor_id
		WHERE e.target_type = 'device_request' AND e.target_id = $1
		ORDER BY e.created_at ASC, e.id ASC`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]AuditEvent, 0)
	for rows.Next() {
		var event AuditEvent
		var diff []byte
		if err := rows.Scan(&event.ID, &event.Actor, &event.ActorName, &event.Action, &event.TargetType, &event.TargetID, &event.RequestID, &event.Source, &event.Result, &diff, &event.CreatedAt); err != nil {
			return nil, err
		}
		if len(diff) > 0 {
			_ = json.Unmarshal(diff, &event.Diff)
		}
		result = append(result, event)
	}
	return result, rows.Err()
}

// ListDeviceRequestOperations returns every operation created for a device
// request (the issuance task links the request id inside its input payload;
// operations.request_id only carries the HTTP request id). Steps are included
// so the portal can render the full processing timeline.
func (s *Store) ListDeviceRequestOperations(ctx context.Context, requestID uuid.UUID) ([]domain.Operation, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id FROM operations
		WHERE input->>'request_id' = $1::text
		ORDER BY created_at ASC, id ASC`, requestID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	result := make([]domain.Operation, 0, len(ids))
	for _, id := range ids {
		op, err := s.GetOperation(ctx, id)
		if err != nil {
			return nil, err
		}
		result = append(result, op)
	}
	return result, nil
}

var errNotFound = errors.New("record not found")

// IsRecordNotFound reports whether an error is a missing row.
func IsRecordNotFound(err error) bool {
	return errors.Is(err, sql.ErrNoRows) || errors.Is(err, errNotFound)
}
