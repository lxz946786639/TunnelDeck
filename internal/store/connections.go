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
	ID                   uuid.UUID  `json:"id"`
	CertificateID        *uuid.UUID `json:"certificate_id,omitempty"`
	CertificateVersionID *uuid.UUID `json:"certificate_version_id,omitempty"`
	ServerEpoch          string     `json:"server_epoch"`
	ConnectionID         string     `json:"connection_id"`
	CommonName           string     `json:"common_name"`
	SourceIP             string     `json:"source_ip,omitempty"`
	VPNIP                string     `json:"vpn_ip,omitempty"`
	StartedAt            *time.Time `json:"started_at,omitempty"`
	EndedAt              *time.Time `json:"ended_at,omitempty"`
	LastSampledAt        *time.Time `json:"last_sampled_at,omitempty"`
	BytesIn              int64      `json:"bytes_in"`
	BytesOut             int64      `json:"bytes_out"`
	EndReason            string     `json:"end_reason,omitempty"`
	Source               string     `json:"source"`
	Confidence           string     `json:"confidence"`
}

// UpsertVPNSession inserts or updates a session snapshot from the agent.
// The database returned ID is deliberately used for the traffic sample: the
// collector generates a new random ID on every poll, while the unique session
// key is (server_epoch, connection_id). Using the input ID would violate the
// traffic_samples foreign key for every reconnect of an existing session.
//
// 证书关联以本次快照解析出的结果为准（EXCLUDED 优先）：OpenVPN 重启后连接编号
// 会复位复用，同一 (server_epoch, connection_id) 可能先后属于不同证书；采集器每
// 次轮询都会按 CN 重新解析证书，因此冲突时必须用新解析的链接覆盖旧值，仅在
// 本次未解析到证书（EXCLUDED 为 NULL）时才退回库里已有的关联。
func (s *Store) UpsertVPNSession(ctx context.Context, session VPNSession) error {
	var persistedID uuid.UUID
	err := s.DB.QueryRowContext(ctx, `
		INSERT INTO vpn_sessions(
			id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name,
			source_ip, vpn_ip, started_at, last_sampled_at, bytes_in, bytes_out, source, confidence)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		ON CONFLICT (server_epoch, connection_id) DO UPDATE SET
			certificate_id = COALESCE(EXCLUDED.certificate_id, vpn_sessions.certificate_id),
			certificate_version_id = COALESCE(EXCLUDED.certificate_version_id, vpn_sessions.certificate_version_id),
			last_sampled_at = EXCLUDED.last_sampled_at,
			bytes_in = EXCLUDED.bytes_in,
			bytes_out = EXCLUDED.bytes_out,
			source_ip = EXCLUDED.source_ip,
			vpn_ip = EXCLUDED.vpn_ip,
			common_name = EXCLUDED.common_name,
			started_at = EXCLUDED.started_at,
			ended_at = NULL,
			end_reason = NULL
		RETURNING id`,
		session.ID, session.CertificateID, session.CertificateVersionID, session.ServerEpoch, session.ConnectionID, session.CommonName,
		nullIfEmpty(session.SourceIP), nullIfEmpty(session.VPNIP),
		session.StartedAt, session.LastSampledAt, session.BytesIn, session.BytesOut,
		session.Source, session.Confidence).Scan(&persistedID)
	if err != nil {
		return err
	}
	if session.LastSampledAt != nil {
		if err := s.UpsertTrafficSample(ctx, persistedID, *session.LastSampledAt, session.BytesIn, session.BytesOut, session.ServerEpoch); err != nil {
			return err
		}
	}
	// 连接采集是 last_seen_at 的主要写入路径：每次快照落库时同步推进证书最近
	// 连接时间。WHERE 中的时间守卫保证乱序/回退的旧快照不会覆盖更新的时间。
	if session.CertificateID != nil {
		seen := session.StartedAt
		if seen == nil {
			seen = session.LastSampledAt
		}
		if seen != nil {
			if _, err := s.DB.ExecContext(ctx, `
				UPDATE certificates SET last_seen_at = $2
				WHERE id = $1 AND (last_seen_at IS NULL OR last_seen_at < $2)`,
				*session.CertificateID, seen.UTC()); err != nil {
				return err
			}
		}
	}
	return nil
}

// FindVPNSessionByID returns one session row by primary key.
func (s *Store) FindVPNSessionByID(ctx context.Context, id uuid.UUID) (*VPNSession, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name,
			COALESCE(host(source_ip), ''), COALESCE(host(vpn_ip), ''), started_at, ended_at,
			last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence
		FROM vpn_sessions WHERE id = $1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions, err := s.scanSessions(rows)
	if err != nil {
		return nil, err
	}
	if len(sessions) == 0 {
		return nil, sql.ErrNoRows
	}
	return &sessions[0], nil
}

// EndVPNSession marks a session as ended.
func (s *Store) EndVPNSession(ctx context.Context, epoch, connectionID, reason string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE vpn_sessions SET ended_at = now(), end_reason = $3
		WHERE server_epoch = $1 AND connection_id = $2 AND ended_at IS NULL`,
		epoch, connectionID, reason)
	return err
}

// EndSessionsNotIn closes active sessions for the given server epoch whose
// connection_id is absent from the provided set. It reconciles the database
// with the live OpenVPN status: a session that vanished from the status
// (server restart resetting CIDs, a missed disconnect hook, or an abrupt
// client drop) would otherwise stay "active" forever and keep showing up in
// the realtime list. An empty present set closes every active session for
// the epoch, which is correct when the server reports zero clients.
func (s *Store) EndSessionsNotIn(ctx context.Context, epoch string, present []string, reason string) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE vpn_sessions SET ended_at = now(), end_reason = $3
		WHERE server_epoch = $1 AND ended_at IS NULL
			AND NOT (connection_id = ANY($2::text[]))`,
		epoch, present, reason)
	return err
}

// ActiveVPNSessions returns sessions that have not ended.
func (s *Store) ActiveVPNSessions(ctx context.Context, limit int) ([]VPNSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name,
			COALESCE(host(source_ip), ''), COALESCE(host(vpn_ip), ''), started_at, ended_at,
			last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence
		FROM vpn_sessions WHERE ended_at IS NULL
		ORDER BY started_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanSessions(rows)
}

func (s *Store) ActiveVPNSessionsByCommonName(ctx context.Context, commonName string) ([]VPNSession, error) {
	query := "SELECT id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name, COALESCE(host(source_ip), ''), COALESCE(host(vpn_ip), ''), started_at, ended_at, last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence FROM vpn_sessions WHERE ended_at IS NULL AND common_name=$1 ORDER BY started_at DESC"
	rows, err := s.DB.QueryContext(ctx, query, commonName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanSessions(rows)
}

// ExpiredCertificateSession is a live session whose certificate's newest
// version has expired. OpenVPN only validates certificates during the TLS
// handshake, so an already established tunnel outlives its certificate's
// not_after; the expiry worker kills these sessions.
type ExpiredCertificateSession struct {
	ServerEpoch  string
	ConnectionID string
	CommonName   string
}

// ActiveSessionsOfExpiredCertificates returns open sessions whose certificate
// common name has its newest version in state 'expired'. Renewing a
// certificate appends a newer version for the same CN, so sessions of a
// renewed certificate are never matched by this query.
func (s *Store) ActiveSessionsOfExpiredCertificates(ctx context.Context) ([]ExpiredCertificateSession, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT s.server_epoch, s.connection_id, s.common_name
		FROM vpn_sessions s
		JOIN LATERAL (
			SELECT v.state FROM certificate_versions v
			WHERE v.common_name = s.common_name
			ORDER BY v.issued_at DESC, v.id DESC LIMIT 1
		) latest ON latest.state = 'expired'
		WHERE s.ended_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ExpiredCertificateSession, 0)
	for rows.Next() {
		var session ExpiredCertificateSession
		if err := rows.Scan(&session.ServerEpoch, &session.ConnectionID, &session.CommonName); err != nil {
			return nil, err
		}
		result = append(result, session)
	}
	return result, rows.Err()
}

// HistoryVPNSessions returns ended sessions only. Active (not-yet-ended)
// sessions are served separately by ActiveVPNSessions, so the two result
// sets are disjoint and the client can concatenate them without duplication.
func (s *Store) HistoryVPNSessions(ctx context.Context, limit int) ([]VPNSession, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name,
			COALESCE(host(source_ip), ''), COALESCE(host(vpn_ip), ''), started_at, ended_at,
			last_sampled_at, bytes_in, bytes_out, COALESCE(end_reason, ''), source, confidence
		FROM vpn_sessions WHERE ended_at IS NOT NULL ORDER BY COALESCE(started_at, last_sampled_at) DESC LIMIT $1`, limit)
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
		if err := rows.Scan(&session.ID, &session.CertificateID, &session.CertificateVersionID,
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
		SELECT id, certificate_id, certificate_version_id, server_epoch, connection_id, common_name,
			COALESCE(host(source_ip), ''), COALESCE(host(vpn_ip), ''), started_at, ended_at,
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
// ended. Used by client-disconnect hook events. The event timestamp guards
// against late hook delivery: a disconnect that happened before a newer
// session started must not close that newer session, so only sessions that
// were already open when the event fired are eligible.
func (s *Store) EndSessionByCN(ctx context.Context, cn, reason string, eventAt time.Time) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE vpn_sessions SET ended_at = now(), end_reason = $2
		WHERE id = (
			SELECT id FROM vpn_sessions WHERE common_name = $1 AND ended_at IS NULL
				AND (started_at IS NULL OR started_at <= $3::timestamptz)
			ORDER BY COALESCE(started_at, last_sampled_at) DESC LIMIT 1)`,
		cn, reason, eventAt)
	return err
}

var _ = errors.Is

// UpsertTrafficSample persists one aggregate snapshot for an existing session.
// Sampling is idempotent per session and second, so collector retries cannot
// create duplicate aggregate points.
func (s *Store) UpsertTrafficSample(ctx context.Context, sessionID uuid.UUID, sampledAt time.Time, bytesIn, bytesOut int64, epoch string) error {
	if sampledAt.IsZero() {
		sampledAt = time.Now().UTC()
	}
	sampledAt = sampledAt.UTC().Truncate(time.Second)
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO traffic_samples(id, session_id, sampled_at, bytes_in, bytes_out, epoch)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (session_id, sampled_at) DO UPDATE SET
			bytes_in = EXCLUDED.bytes_in,
			bytes_out = EXCLUDED.bytes_out,
			epoch = EXCLUDED.epoch`,
		uuid.New(), sessionID, sampledAt, bytesIn, bytesOut, epoch)
	return err
}

// TouchCertificateLastSeenByCN advances the certificate's last_seen_at for a
// common name, used by the connect hook so a fresh connection is reflected
// immediately. The timestamp guard keeps out-of-order events from rewinding a
// newer value. An unknown CN is a no-op, not an error.
func (s *Store) TouchCertificateLastSeenByCN(ctx context.Context, cn string, at time.Time) error {
	cert, err := s.FindCertificateByCN(ctx, cn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `
		UPDATE certificates SET last_seen_at = $2
		WHERE id = $1 AND (last_seen_at IS NULL OR last_seen_at < $2)`,
		cert.CertificateID, at.UTC())
	return err
}

// nullIfEmpty maps an empty string to nil so inet columns receive NULL
// instead of an invalid empty string literal.
func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
