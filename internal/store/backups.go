package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// BackupRecord mirrors one row of the backup_records table.
type BackupRecord struct {
	ID         uuid.UUID  `json:"id"`
	Components any        `json:"components"`
	StorageRef string     `json:"storage_ref"`
	SHA256     string     `json:"sha256"`
	Encrypted  bool       `json:"encrypted"`
	State      string     `json:"state"`
	CreatedBy  *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	VerifiedAt *time.Time `json:"verified_at,omitempty"`
	RestoredAt *time.Time `json:"restored_at,omitempty"`
}

// CreateBackupRecord inserts a new backup record.
func (s *Store) CreateBackupRecord(ctx context.Context, components any, storageRef, sha256 string, encrypted bool, actorID *uuid.UUID) (uuid.UUID, error) {
	id := uuid.New()
	body, err := json.Marshal(components)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = s.DB.ExecContext(ctx, `
		INSERT INTO backup_records(id, components, storage_ref, sha256, encrypted, state, created_by)
		VALUES ($1, $2, $3, $4, $5, 'running', $6)`,
		id, body, storageRef, sha256, encrypted, actorID)
	return id, err
}

// CompleteBackupRecord marks a backup as complete.
func (s *Store) CompleteBackupRecord(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE backup_records SET state = 'complete' WHERE id = $1", id)
	return err
}

// FailBackupRecord marks a backup as failed.
func (s *Store) FailBackupRecord(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE backup_records SET state = 'failed' WHERE id = $1", id)
	return err
}

// VerifyBackupRecord marks a backup as verified.
func (s *Store) VerifyBackupRecord(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE backup_records SET state = 'complete', verified_at = now() WHERE id = $1", id)
	return err
}

func scanBackupRecord(rows interface{ Scan(...any) error }) (BackupRecord, error) {
	var record BackupRecord
	var components []byte
	if err := rows.Scan(&record.ID, &components, &record.StorageRef, &record.SHA256,
		&record.Encrypted, &record.State, &record.CreatedBy, &record.CreatedAt,
		&record.VerifiedAt, &record.RestoredAt); err != nil {
		return BackupRecord{}, err
	}
	if err := json.Unmarshal(components, &record.Components); err != nil {
		return BackupRecord{}, err
	}
	return record, nil
}

// ListBackupRecords returns recent backup records.
func (s *Store) ListBackupRecords(ctx context.Context, limit int) ([]BackupRecord, error) {
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, components, storage_ref, sha256, encrypted, state, created_by, created_at, verified_at, restored_at
		FROM backup_records ORDER BY created_at DESC LIMIT $1`, limit)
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

// FindBackupRecord returns one backup record by ID.
func (s *Store) FindBackupRecord(ctx context.Context, id uuid.UUID) (BackupRecord, error) {
	return scanBackupRecord(s.DB.QueryRowContext(ctx, `
		SELECT id, components, storage_ref, sha256, encrypted, state, created_by, created_at, verified_at, restored_at
		FROM backup_records WHERE id = $1`, id))
}

// LatestServerConfigRevision returns the newest server configuration metadata.
func (s *Store) LatestServerConfigRevision(ctx context.Context) (map[string]any, error) {
	var body []byte
	if err := s.DB.QueryRowContext(ctx, `
		SELECT values FROM server_config_revisions ORDER BY version DESC LIMIT 1`).Scan(&body); err != nil {
		return nil, err
	}
	var values map[string]any
	if err := json.Unmarshal(body, &values); err != nil {
		return nil, err
	}
	return values, nil
}

// LatestNetworkConfigRevision returns the newest applied network configuration metadata.
func (s *Store) LatestNetworkConfigRevision(ctx context.Context) (map[string]any, error) {
	var body []byte
	if err := s.DB.QueryRowContext(ctx, `
		SELECT values FROM network_config_revisions WHERE state = 'applied' ORDER BY version DESC LIMIT 1`).Scan(&body); err != nil {
		return nil, err
	}
	var values map[string]any
	if err := json.Unmarshal(body, &values); err != nil {
		return nil, err
	}
	return values, nil
}

// MarkBackupRestored records a verified restore and clears the running state.
func (s *Store) MarkBackupRestored(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE backup_records SET state = 'restored', restored_at = now(), verified_at = COALESCE(verified_at, now()) WHERE id = $1 AND state = 'complete'", id)
	return err
}
