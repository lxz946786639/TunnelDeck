package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ClientPackage mirrors one row of the client_packages table.
type ClientPackage struct {
	ID          uuid.UUID  `json:"id"`
	Platform    string     `json:"platform"`
	Name        string     `json:"name"`
	Version     string     `json:"version"`
	Kind        string     `json:"kind"`
	StorageRef  string     `json:"storage_ref"`
	ExternalURL string     `json:"external_url"`
	SHA256      string     `json:"sha256"`
	Description string     `json:"description"`
	State       string     `json:"state"`
	CreatedBy   *uuid.UUID `json:"created_by"`
	CreatedAt   time.Time  `json:"created_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

// CreateClientPackage stores a new client package record.
func (s *Store) CreateClientPackage(ctx context.Context, pkg ClientPackage) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO client_packages(id, platform, name, version, kind, storage_ref, external_url, sha256, description, state, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'draft',$10)`,
		pkg.ID, pkg.Platform, pkg.Name, pkg.Version, pkg.Kind, pkg.StorageRef, pkg.ExternalURL, pkg.SHA256, pkg.Description, uuidNull(pkg.CreatedBy))
	return err
}

// uuidNull converts a nullable UUID pointer into a uuid.NullUUID suitable for
// database scanning and binding.
func uuidNull(id *uuid.UUID) uuid.NullUUID {
	if id == nil {
		return uuid.NullUUID{}
	}
	return uuid.NullUUID{UUID: *id, Valid: true}
}

// CreateClientPackagePublished stores a client package record already marked
// as published. It is used by the first-start seeding of bundled installers,
// which have no human creator (created_by NULL).
func (s *Store) CreateClientPackagePublished(ctx context.Context, pkg ClientPackage) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO client_packages(id, platform, name, version, kind, storage_ref, external_url, sha256, description, state, created_by, published_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'published',$10, now())`,
		pkg.ID, pkg.Platform, pkg.Name, pkg.Version, pkg.Kind, pkg.StorageRef, pkg.ExternalURL, pkg.SHA256, pkg.Description, uuidNull(pkg.CreatedBy))
	return err
}

// ListClientPackages returns packages filtered by state.
func (s *Store) ListClientPackages(ctx context.Context, state string, limit int) ([]ClientPackage, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := `
		SELECT id, platform, name, version, kind, storage_ref, external_url, sha256, description, state, created_by, created_at, published_at
		FROM client_packages`
	args := make([]any, 0, 2)
	if state != "" {
		query += ` WHERE state = $1`
		args = append(args, state)
	}
	query += ` ORDER BY created_at DESC, id DESC LIMIT $` + itoaLimit(len(args)+1)
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ClientPackage, 0)
	for rows.Next() {
		var pkg ClientPackage
		if err := rows.Scan(&pkg.ID, &pkg.Platform, &pkg.Name, &pkg.Version, &pkg.Kind, &pkg.StorageRef, &pkg.ExternalURL, &pkg.SHA256, &pkg.Description, &pkg.State, &pkg.CreatedBy, &pkg.CreatedAt, &pkg.PublishedAt); err != nil {
			return nil, err
		}
		result = append(result, pkg)
	}
	return result, rows.Err()
}

// FindClientPackage returns one package by id.
func (s *Store) FindClientPackage(ctx context.Context, id uuid.UUID) (ClientPackage, error) {
	var pkg ClientPackage
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, platform, name, version, kind, storage_ref, external_url, sha256, description, state, created_by, created_at, published_at
		FROM client_packages WHERE id = $1`, id).
		Scan(&pkg.ID, &pkg.Platform, &pkg.Name, &pkg.Version, &pkg.Kind, &pkg.StorageRef, &pkg.ExternalURL, &pkg.SHA256, &pkg.Description, &pkg.State, &pkg.CreatedBy, &pkg.CreatedAt, &pkg.PublishedAt)
	return pkg, err
}

// PublishClientPackage marks a draft package as published.
func (s *Store) PublishClientPackage(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE client_packages SET state = 'published', published_at = now() WHERE id = $1 AND state = 'draft'`, id)
	return err
}

// WithdrawClientPackage marks a published package as withdrawn.
func (s *Store) WithdrawClientPackage(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE client_packages SET state = 'withdrawn' WHERE id = $1 AND state = 'published'`, id)
	return err
}

// UpdateClientPackage updates the operator-editable metadata of one package
// (name, version, description, external link). Kind, storage reference,
// digest, state and creator are immutable. Returns true when a row was updated.
func (s *Store) UpdateClientPackage(ctx context.Context, id uuid.UUID, name, version, description, externalURL string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `
		UPDATE client_packages SET name = $2, version = $3, description = $4, external_url = $5 WHERE id = $1`,
		id, name, version, description, externalURL)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// RecordClientPackageEvent appends a package event.
func (s *Store) RecordClientPackageEvent(ctx context.Context, packageID uuid.UUID, userID *uuid.UUID, eventType, result string) error {
	_, err := s.DB.ExecContext(ctx, `
		INSERT INTO client_package_events(id, package_id, user_id, event_type, result)
		VALUES ($1,$2,$3,$4,$5)`, uuid.New(), packageID, userID, eventType, result)
	return err
}

// ServerConfigRevision mirrors one row of the server_config_revisions table.
type ServerConfigRevision struct {
	ID         uuid.UUID  `json:"id"`
	Version    int        `json:"version"`
	Values     any        `json:"values"`
	Diff       any        `json:"diff"`
	Precheck   any        `json:"precheck"`
	State      string     `json:"state"`
	PreviousID *uuid.UUID `json:"previous_id,omitempty"`
	CreatedBy  *uuid.UUID `json:"created_by,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	AppliedAt  *time.Time `json:"applied_at,omitempty"`
}

// CreateServerConfigRevision stores a new server config revision.
func (s *Store) CreateServerConfigRevision(ctx context.Context, rev ServerConfigRevision) error {
	values, _ := json.Marshal(rev.Values)
	diff, _ := json.Marshal(rev.Diff)
	precheck, _ := json.Marshal(rev.Precheck)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Preview requests can arrive concurrently from multiple admin tabs. Lock
	// the revision stream while deriving MAX(version)+1 so the history remains
	// strictly ordered instead of creating duplicate version numbers.
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "server_config_revisions"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO server_config_revisions(id, version, values, diff, precheck, state, previous_id, created_by)
		VALUES ($1, COALESCE((SELECT MAX(version) FROM server_config_revisions), 0) + 1, $2, $3, $4, 'draft', $5, $6)`,
		rev.ID, values, diff, precheck, rev.PreviousID, rev.CreatedBy); err != nil {
		return err
	}
	return tx.Commit()
}

// ListServerConfigRevisions returns newest revisions.
func (s *Store) ListServerConfigRevisions(ctx context.Context, limit int) ([]ServerConfigRevision, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, version, values, diff, precheck, state, previous_id, created_by, created_at, applied_at
		FROM server_config_revisions ORDER BY version DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ServerConfigRevision, 0)
	for rows.Next() {
		var rev ServerConfigRevision
		var values, diff, precheck []byte
		if err := rows.Scan(&rev.ID, &rev.Version, &values, &diff, &precheck, &rev.State, &rev.PreviousID, &rev.CreatedBy, &rev.CreatedAt, &rev.AppliedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(values, &rev.Values)
		_ = json.Unmarshal(diff, &rev.Diff)
		_ = json.Unmarshal(precheck, &rev.Precheck)
		result = append(result, rev)
	}
	return result, rows.Err()
}

// FindServerConfigRevision returns one revision by id.
func (s *Store) FindServerConfigRevision(ctx context.Context, id uuid.UUID) (ServerConfigRevision, error) {
	var rev ServerConfigRevision
	var values, diff, precheck []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, version, values, diff, precheck, state, previous_id, created_by, created_at, applied_at
		FROM server_config_revisions WHERE id = $1`, id).
		Scan(&rev.ID, &rev.Version, &values, &diff, &precheck, &rev.State, &rev.PreviousID, &rev.CreatedBy, &rev.CreatedAt, &rev.AppliedAt)
	if err != nil {
		return ServerConfigRevision{}, err
	}
	_ = json.Unmarshal(values, &rev.Values)
	_ = json.Unmarshal(diff, &rev.Diff)
	_ = json.Unmarshal(precheck, &rev.Precheck)
	return rev, nil
}

// DeleteServerConfigRevision hard-deletes one server config revision, but only
// when it is still a draft. Applied/rolled_back revisions anchor the rollback
// chain (previous_id) and must never disappear. The state guard lives in the
// SQL statement so the policy has a single source of truth; the boolean return
// reports whether a row was actually removed.
func (s *Store) DeleteServerConfigRevision(ctx context.Context, id uuid.UUID) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `
		DELETE FROM server_config_revisions WHERE id = $1 AND state = 'draft'`, id)
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// HasActiveServerConfigApplyForRevision reports whether a queued/running
// server config apply task still references the revision. Deleting such a
// revision mid-flight would fail the task, so the API rejects it first.
func (s *Store) HasActiveServerConfigApplyForRevision(ctx context.Context, id uuid.UUID) (bool, error) {
	var exists bool
	err := s.DB.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM operations
			WHERE type = 'server_config_apply'
			  AND state IN ('queued', 'running')
			  AND input->>'revision_id' = $1
		)`, id.String()).Scan(&exists)
	return exists, err
}

// SeedDefaultServerConfig inserts an initial applied server config revision
// when the table is empty. It is idempotent: once any revision exists the
// call is a no-op, so restarting the API never creates duplicate versions.
// The revision is attributed to the system (created_by NULL) and marked with
// precheck source "server.conf" so it is distinguishable from manual edits.
func (s *Store) SeedDefaultServerConfig(ctx context.Context, values map[string]any) (bool, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "server_config_revisions"); err != nil {
		return false, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_config_revisions").Scan(&count); err != nil {
		return false, err
	}
	if count > 0 {
		return false, tx.Commit()
	}
	precheck := map[string]any{"status": "ok", "source": "server.conf"}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO server_config_revisions(id, version, values, diff, precheck, state, previous_id, created_by, applied_at)
		VALUES ($1, 1, $2, '[]'::jsonb, $3, 'applied', NULL, NULL, now())`,
		uuid.New(), mustJSON(values), mustJSON(precheck)); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// MarkServerConfigApplied marks one revision as the sole applied revision.
// Older applied rows remain in history as rolled_back revisions so the state
// column describes the effective configuration unambiguously.
func (s *Store) MarkServerConfigApplied(ctx context.Context, id uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE server_config_revisions
		SET state = 'rolled_back'
		WHERE state = 'applied' AND id <> $1`, id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE server_config_revisions
		SET state = 'applied', applied_at = now()
		WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return errors.New("server config revision not found")
	}
	return tx.Commit()
}

// MarkServerConfigRolledBack marks a revision as rolled back.
func (s *Store) MarkServerConfigRolledBack(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE server_config_revisions SET state = 'rolled_back' WHERE id = $1`, id)
	return err
}

// MarkServerConfigRollback atomically moves the current applied revision back
// to rolled_back and makes the selected predecessor the sole applied revision.
func (s *Store) MarkServerConfigRollback(ctx context.Context, currentID, targetID uuid.UUID) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		UPDATE server_config_revisions SET state = 'rolled_back'
		WHERE state = 'applied' AND id <> $1`, targetID); err != nil {
		return err
	}
	current, err := tx.ExecContext(ctx, `
		UPDATE server_config_revisions SET state = 'rolled_back'
		WHERE id = $1 AND state = 'applied'`, currentID)
	if err != nil {
		return err
	}
	if affected, _ := current.RowsAffected(); affected != 1 {
		return errors.New("current server config revision is not applied")
	}
	target, err := tx.ExecContext(ctx, `
		UPDATE server_config_revisions SET state = 'applied', applied_at = now()
		WHERE id = $1`, targetID)
	if err != nil {
		return err
	}
	if affected, _ := target.RowsAffected(); affected != 1 {
		return errors.New("target server config revision not found")
	}
	return tx.Commit()
}

// LatestServerConfig returns the newest applied revision values.
func (s *Store) LatestServerConfig(ctx context.Context) (ServerConfigRevision, error) {
	var rev ServerConfigRevision
	var values, diff, precheck []byte
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, version, values, diff, precheck, state, previous_id, created_by, created_at, applied_at
		FROM server_config_revisions WHERE state = 'applied' ORDER BY version DESC LIMIT 1`).
		Scan(&rev.ID, &rev.Version, &values, &diff, &precheck, &rev.State, &rev.PreviousID, &rev.CreatedBy, &rev.CreatedAt, &rev.AppliedAt)
	if err != nil {
		return ServerConfigRevision{}, err
	}
	_ = json.Unmarshal(values, &rev.Values)
	_ = json.Unmarshal(diff, &rev.Diff)
	_ = json.Unmarshal(precheck, &rev.Precheck)
	return rev, nil
}

func itoaLimit(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}
