package store

import (
	"context"

	"github.com/google/uuid"
)

// DeleteAuditEventsBefore deletes audit events older than the given number of
// days. It returns the number of deleted rows.
func (s *Store) DeleteAuditEventsBefore(ctx context.Context, days int) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		DELETE FROM audit_events WHERE created_at < now() - make_interval(days => $1)`, days)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// DeleteExpiredVPNSessions deletes ended sessions (and their traffic samples
// and connection events) whose last activity is older than the given number
// of days. Active sessions are never touched.
func (s *Store) DeleteExpiredVPNSessions(ctx context.Context, days int) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `
		DELETE FROM vpn_sessions
		WHERE ended_at IS NOT NULL
			AND COALESCE(ended_at, last_sampled_at, started_at) < now() - make_interval(days => $1)`, days)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ListExpiredBackupRecords returns backup records older than the given number
// of days that are no longer in a running state.
func (s *Store) ListExpiredBackupRecords(ctx context.Context, days int) ([]BackupRecord, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, components, storage_ref, sha256, encrypted, state, created_by, created_at, verified_at, restored_at
		FROM backup_records
		WHERE created_at < now() - make_interval(days => $1) AND state <> 'running'
		ORDER BY created_at`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]BackupRecord, 0)
	for rows.Next() {
		record, err := scanBackupRecord(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

// DeleteBackupRecord removes one backup record row.
func (s *Store) DeleteBackupRecord(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM backup_records WHERE id = $1", id)
	return err
}
