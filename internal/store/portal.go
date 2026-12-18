package store

import (
	"context"
	"database/sql"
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
}

// CreateDeviceRequest stores a portal-submitted device request.
func (s *Store) CreateDeviceRequest(ctx context.Context, req DeviceRequest) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO device_requests(id, user_id, device_id, kind, device_name, platform, reason, state)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'pending')`,
		req.ID, req.UserID, req.DeviceID, req.Kind, req.DeviceName, req.Platform, req.Reason)
	return err
}

// ListDeviceRequests returns requests for a user, newest first.
func (s *Store) ListDeviceRequests(ctx context.Context, userID *uuid.UUID, limit int) ([]DeviceRequest, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := `
		SELECT id, user_id, device_id, kind, device_name, platform, reason, state, reviewed_by, reviewed_at, created_at
		FROM device_requests`
	args := make([]any, 0, 2)
	if userID != nil {
		query += ` WHERE user_id = $1`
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
		var req DeviceRequest
		if err := rows.Scan(&req.ID, &req.UserID, &req.DeviceID, &req.Kind, &req.DeviceName, &req.Platform, &req.Reason, &req.State, &req.ReviewedBy, &req.ReviewedAt, &req.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, req)
	}
	return result, rows.Err()
}

// UpdateDeviceRequestState changes the review state of a request.
func (s *Store) UpdateDeviceRequestState(ctx context.Context, id uuid.UUID, state string, reviewerID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE device_requests SET state = $2, reviewed_by = $3, reviewed_at = now() WHERE id = $1`,
		id, state, reviewerID)
	return err
}

// ListUserSessions returns sessions for devices owned by a user.
func (s *Store) ListUserSessions(ctx context.Context, userID uuid.UUID, limit int) ([]VPNSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT s.id, s.device_id, s.certificate_id, s.server_epoch, s.connection_id, s.common_name,
		       s.source_ip, s.vpn_ip, s.started_at, s.ended_at, s.last_sampled_at,
		       s.bytes_in, s.bytes_out, s.end_reason, s.source, s.confidence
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

// UserTrafficSummary sums bytes for a user's devices within a window.
func (s *Store) UserTrafficSummary(ctx context.Context, userID uuid.UUID, window string) (TrafficSummary, error) {
	interval := "1 day"
	switch window {
	case "week":
		interval = "7 days"
	case "month":
		interval = "30 days"
	}
	var summary TrafficSummary
	err := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(s.bytes_in), 0), COALESCE(SUM(s.bytes_out), 0), COUNT(*)
		FROM vpn_sessions s
		JOIN devices d ON d.id = s.device_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		  AND COALESCE(s.started_at, s.last_sampled_at) >= now() - ($2 || ' days')::interval`,
		userID, map[string]string{"1 day": "1", "7 days": "7", "30 days": "30"}[interval]).
		Scan(&summary.BytesIn, &summary.BytesOut, &summary.Sessions)
	summary.Window = window
	return summary, err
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
	return d, nil
}

var errNotFound = errors.New("record not found")

// IsRecordNotFound reports whether an error is a missing row.
func IsRecordNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) || errors.Is(err, errNotFound) }
