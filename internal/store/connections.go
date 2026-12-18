package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// VPNSession mirrors one row of the vpn_sessions table.
type VPNSession struct {
	ID           uuid.UUID  `json:"id"`
	DeviceID     *uuid.UUID `json:"device_id,omitempty"`
	CertificateID *uuid.UUID `json:"certificate_id,omitempty"`
	ServerEpoch  string     `json:"server_epoch"`
	ConnectionID string     `json:"connection_id"`
	CommonName   string     `json:"common_name"`
	SourceIP     string     `json:"source_ip,omitempty"`
	VPNIP        string     `json:"vpn_ip,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	LastSampledAt *time.Time `json:"last_sampled_at,omitempty"`
	BytesIn      int64      `json:"bytes_in"`
	BytesOut     int64      `json:"bytes_out"`
	EndReason    string     `json:"end_reason,omitempty"`
	Source       string     `json:"source"`
	Confidence   string     `json:"confidence"`
}

// UpsertVPNSession inserts or updates a session snapshot from the agent.
func (s *Store) UpsertVPNSession(ctx context.Context, session VPNSession) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO vpn_sessions(
			id, device_id, certificate_id, server_epoch, connection_id, common_name,
			source_ip, vpn_ip, started_at, last_sampled_at, bytes_in, bytes_out, source, confidence)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (server_epoch, connection_id) DO UPDATE SET
			last_sampled_at = EXCLUDED.last_sampled_at,
			bytes_in = EXCLUDED.bytes_in,
			bytes_out = EXCLUDED.bytes_out,
			source_ip = EXCLUDED.source_ip,
			vpn_ip = EXCLUDED.vpn_ip`,
		session.ID, session.DeviceID, session.CertificateID, session.ServerEpoch,
		session.ConnectionID, session.CommonName, session.SourceIP, session.VPNIP,
		session.StartedAt, session.LastSampledAt, session.BytesIn, session.BytesOut,
		session.Source, session.Confidence)
	return err
}

// EndVPNSession marks a session as ended.
func (s *Store) EndVPNSession(ctx context.Context, epoch, connectionID, reason string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE vpn_sessions SET ended_at = now(), end_reason = $3
		WHERE server_epoch = $1 AND connection_id = $2 AND ended_at IS NULL`,
		epoch, connectionID, reason)
	return err
}

// ActiveVPNSessions returns sessions that have not ended.
func (s *Store) ActiveVPNSessions(ctx context.Context, limit int) ([]VPNSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, device_id, certificate_id, server_epoch, connection_id, common_name,
			COALESCE(source_ip::text, ''), COALESCE(vpn_ip::text, ''), started_at, ended_at,
			last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence
		FROM vpn_sessions WHERE ended_at IS NULL
		ORDER BY started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanSessions(rows)
}

// HistoryVPNSessions returns recent sessions including ended ones.
func (s *Store) HistoryVPNSessions(ctx context.Context, limit int) ([]VPNSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, device_id, certificate_id, server_epoch, connection_id, common_name,
			COALESCE(source_ip::text, ''), COALESCE(vpn_ip::text, ''), started_at, ended_at,
			last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence
		FROM vpn_sessions ORDER BY COALESCE(started_at, last_sampled_at) DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanSessions(rows)
}

func (s *Store) scanSessions(rows *sql.Rows) ([]VPNSession, error) {
	result := make([]VPNSession, 0)
	for rows.Next() {
		var session VPNSession
		if err := rows.Scan(&session.ID, &session.DeviceID, &session.CertificateID,
			&session.ServerEpoch, &session.ConnectionID, &session.CommonName,
			&session.SourceIP, &session.VPNIP, &session.StartedAt, &session.EndedAt,
			&session.LastSampledAt, &session.BytesIn, &session.BytesOut,
			&session.EndReason, &session.Source, &session.Confidence); err != nil {
			return nil, err
		}
		result = append(result, session)
	}
	return result, rows.Err()
}

// TrafficSummary aggregates bytes for a time window.
type TrafficSummary struct {
	Window   string `json:"window"`
	BytesIn  int64  `json:"bytes_in"`
	BytesOut int64  `json:"bytes_out"`
	Sessions int    `json:"sessions"`
}

// TrafficSummaryStats returns traffic totals for the given window.
func (s *Store) TrafficSummaryStats(ctx context.Context, window string) (TrafficSummary, error) {
	interval := "24 hours"
	switch window {
	case "week":
		interval = "7 days"
	case "month":
		interval = "30 days"
	}
	var summary TrafficSummary
	err := s.DB.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(bytes_in), 0), COALESCE(SUM(bytes_out), 0), COUNT(*)
		FROM vpn_sessions
		WHERE COALESCE(started_at, last_sampled_at) >= now() - ($1 || ' days')::interval`,
		map[string]string{"24 hours": "1", "7 days": "7", "30 days": "30"}[interval]).
		Scan(&summary.BytesIn, &summary.BytesOut, &summary.Sessions)
	summary.Window = window
	return summary, err
}

// RecordConnectionEvent appends an event to the connection event log.
func (s *Store) RecordConnectionEvent(ctx context.Context, sessionID uuid.UUID, eventKey, eventType string, eventAt time.Time, source, confidence string, payload any) error {
	body, _ := json.Marshal(payload)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO connection_events(id, session_id, event_key, event_type, event_at, source, confidence, payload)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (event_key) DO NOTHING`,
		uuid.New(), sessionID, eventKey, eventType, eventAt, source, confidence, body)
	return err
}


// FindLatestSessionByCN returns the most recent session for a common name,
// used to associate hook events with the snapshot-tracked session.
func (s *Store) FindLatestSessionByCN(ctx context.Context, cn string) (*VPNSession, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, device_id, certificate_id, server_epoch, connection_id, common_name,
			COALESCE(source_ip::text, ''), COALESCE(vpn_ip::text, ''), started_at, ended_at,
			last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence
		FROM vpn_sessions WHERE common_name = $1
		ORDER BY COALESCE(started_at, last_sampled_at) DESC LIMIT 1`, cn)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions, err := s.scanSessions(rows)
	if err != nil || len(sessions) == 0 {
		return nil, err
	}
	return &sessions[0], nil
}

// EndSessionByCN marks the most recent open session for a common name as
// ended. Used by client-disconnect hook events.
func (s *Store) EndSessionByCN(ctx context.Context, cn, reason string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE vpn_sessions SET ended_at = now(), end_reason = $2
		WHERE id = (
			SELECT id FROM vpn_sessions WHERE common_name = $1 AND ended_at IS NULL
			ORDER BY COALESCE(started_at, last_sampled_at) DESC LIMIT 1)`,
		cn, reason)
	return err
}
var _ = errors.Is
