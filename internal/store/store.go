package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"

	"ovpn-admin/internal/domain"
)

type Store struct{ DB *sql.DB }

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	db, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(12)
	db.SetMaxIdleConns(4)
	db.SetConnMaxIdleTime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Store{DB: db}, nil
}

func (s *Store) Close() error { return s.DB.Close() }

func (s *Store) Migrate(ctx context.Context, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)
	if _, err := s.DB.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (version BIGINT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())"); err != nil {
		return err
	}
	for _, name := range files {
		version, err := strconv.ParseInt(strings.SplitN(name, "_", 2)[0], 10, 64)
		if err != nil {
			return fmt.Errorf("invalid migration name %s: %w", name, err)
		}
		var applied bool
		if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, string(body)); err == nil {
			_, err = tx.ExecContext(ctx, "INSERT INTO schema_migrations(version) VALUES ($1)", version)
		}
		if err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) FindUserByUsername(ctx context.Context, username string) (domain.User, string, error) {
	row := s.DB.QueryRowContext(ctx, "SELECT id, username, display_name, role, account_type, state, valid_from, valid_until, temporary, note, password_hash, must_change_password, created_at, updated_at FROM users WHERE username = $1", username)
	var u domain.User
	var passwordHash, role, state string
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &passwordHash, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt); err != nil {
		return domain.User{}, "", err
	}
	u.Role, u.State = domain.Role(role), domain.AccountState(state)
	return u, passwordHash, nil
}

func (s *Store) FindUser(ctx context.Context, id uuid.UUID) (domain.User, error) {
	row := s.DB.QueryRowContext(ctx, "SELECT id, username, display_name, role, account_type, state, valid_from, valid_until, temporary, note, must_change_password, created_at, updated_at FROM users WHERE id = $1", id)
	var u domain.User
	var role, state string
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt); err != nil {
		return domain.User{}, err
	}
	u.Role, u.State = domain.Role(role), domain.AccountState(state)
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context, limit int) ([]domain.User, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id, username, display_name, role, account_type, state, valid_from, valid_until, temporary, note, must_change_password, created_at, updated_at FROM users ORDER BY created_at DESC, id DESC LIMIT $1", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.User, 0)
	for rows.Next() {
		var u domain.User
		var role, state string
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt); err != nil {
			return nil, err
		}
		u.Role, u.State = domain.Role(role), domain.AccountState(state)
		result = append(result, u)
	}
	return result, rows.Err()
}

func (s *Store) CreateUser(ctx context.Context, u domain.User, passwordHash string) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO users(id, username, display_name, role, account_type, state, valid_from, valid_until, temporary, note, password_hash, must_change_password) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)", u.ID, u.Username, u.DisplayName, u.Role, u.AccountType, u.State, u.ValidFrom, u.ValidUntil, u.Temporary, u.Note, passwordHash, u.MustChangePassword)
	return err
}

func (s *Store) SetUserState(ctx context.Context, id uuid.UUID, state domain.AccountState) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET state = $2, updated_at = now() WHERE id = $1", id, state)
	return err
}

// MarkAccountExpirePending records that expiry cleanup has started but has not
// completed. Keeping this state out of the normal expired/active selection lets
// the worker retry after a partial PKI, CRL or disconnect failure without
// repeatedly selecting already-completed accounts.
func (s *Store) MarkAccountExpirePending(ctx context.Context, id uuid.UUID) (bool, error) {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE users SET state = 'expiring', updated_at = now()
		WHERE id = $1 AND state IN ('active', 'first_login', 'expiring')
		  AND valid_until IS NOT NULL AND valid_until <= now()`, id)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// UpdateUserAccount changes editable account attributes. It never touches the
// password hash; password rotation goes through SetPassword.
func (s *Store) UpdateUserAccount(ctx context.Context, id uuid.UUID, displayName string, role domain.Role, validUntil *time.Time, note string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET display_name = $2, role = $3, valid_until = $4, note = $5, updated_at = now() WHERE id = $1", id, displayName, role, validUntil, note)
	return err
}

// CountActiveAdmins counts enabled admin accounts, used to protect the last
// administrator from being disabled or demoted.
func (s *Store) CountActiveAdmins(ctx context.Context) (int, error) {
	var count int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role = 'admin' AND state IN ('active', 'first_login')").Scan(&count)
	return count, err
}

func (s *Store) CountOwnedDevices(ctx context.Context, userID uuid.UUID) (int, error) {
	var count int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM devices WHERE user_id = $1 AND deleted_at IS NULL", userID).Scan(&count)
	return count, err
}

func (s *Store) UpdateLoginFailure(ctx context.Context, id uuid.UUID, count int, lockedUntil *time.Time) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET failed_login_count = $2, locked_until = $3, updated_at = now() WHERE id = $1", id, count, lockedUntil)
	return err
}

func (s *Store) ClearLoginFailure(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET failed_login_count = 0, locked_until = NULL, last_login_at = now(), updated_at = now() WHERE id = $1", id)
	return err
}

func (s *Store) SetPassword(ctx context.Context, id uuid.UUID, passwordHash string, mustChange bool) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET password_hash = $2, must_change_password = $3, state = CASE WHEN state = 'first_login' AND $3 = false THEN 'active' ELSE state END, password_changed_at = now(), failed_login_count = 0, locked_until = NULL, updated_at = now() WHERE id = $1", id, passwordHash, mustChange)
	return err
}

func (s *Store) CreateSession(ctx context.Context, id, userID uuid.UUID, token, csrf string, now, idle, absolute time.Time, sourceIP, userAgent string) error {
	tokenHash, csrfHash := sha256.Sum256([]byte(token)), sha256.Sum256([]byte(csrf))
	_, err := s.DB.ExecContext(ctx, "INSERT INTO auth_sessions(id, user_id, token_hash, csrf_hash, created_at, last_seen_at, idle_expires_at, absolute_expires_at, source_ip, user_agent) VALUES ($1,$2,$3,$4,$5,$5,$6,$7,$8,$9)", id, userID, tokenHash[:], csrfHash[:], now, idle, absolute, sourceIP, userAgent)
	return err
}

func (s *Store) FindSession(ctx context.Context, token string, idleDuration time.Duration) (uuid.UUID, uuid.UUID, string, error) {
	tokenHash := sha256.Sum256([]byte(token))
	var sessionID, userID uuid.UUID
	var csrfHash []byte
	var idle, absolute time.Time
	if err := s.DB.QueryRowContext(ctx, "SELECT id, user_id, csrf_hash, idle_expires_at, absolute_expires_at FROM auth_sessions WHERE token_hash = $1 AND revoked_at IS NULL", tokenHash[:]).Scan(&sessionID, &userID, &csrfHash, &idle, &absolute); err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	now := time.Now().UTC()
	if now.After(idle) || now.After(absolute) {
		_ = s.RevokeSession(ctx, sessionID)
		return uuid.Nil, uuid.Nil, "", sql.ErrNoRows
	}
	nextIdle := now.Add(idleDuration)
	if nextIdle.After(absolute) {
		nextIdle = absolute
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE auth_sessions SET last_seen_at = now(), idle_expires_at = $2 WHERE id = $1", sessionID, nextIdle); err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	return sessionID, userID, hex.EncodeToString(csrfHash), nil
}

func (s *Store) RevokeSession(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at = now() WHERE id = $1", id)
	return err
}

func (s *Store) RevokeUserSessions(ctx context.Context, userID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL", userID)
	return err
}

func (s *Store) ListDevices(ctx context.Context, userID *uuid.UUID, limit int) ([]domain.Device, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query, args := "SELECT id, user_id, name, platform, COALESCE(current_cn,''), state, note, config_ready, last_seen_at, created_at, active_routing_policy_revision_id FROM devices WHERE deleted_at IS NULL ORDER BY created_at DESC LIMIT $1", []any{limit}
	if userID != nil {
		query = "SELECT id, user_id, name, platform, COALESCE(current_cn,''), state, note, config_ready, last_seen_at, created_at, active_routing_policy_revision_id FROM devices WHERE deleted_at IS NULL AND user_id = $1 ORDER BY created_at DESC LIMIT $2"
		args = []any{*userID, limit}
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.Device, 0)
	for rows.Next() {
		var d domain.Device
		var state string
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CurrentCN, &state, &d.Note, &d.ConfigReady, &d.LastSeenAt, &d.CreatedAt, &d.PolicyRevision); err != nil {
			return nil, err
		}
		d.State = domain.DeviceState(state)
		result = append(result, d)
	}
	return result, rows.Err()
}

func (s *Store) ListDevicesAfter(ctx context.Context, userID *uuid.UUID, after time.Time, afterID uuid.UUID, limit int) ([]domain.Device, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := "SELECT id, user_id, name, platform, COALESCE(current_cn,''), state, note, config_ready, last_seen_at, created_at, active_routing_policy_revision_id FROM devices WHERE deleted_at IS NULL AND (created_at, id) < ($1, $2)"
	args := []any{after, afterID}
	if userID != nil {
		query += " AND user_id = $3"
		args = append(args, *userID)
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT $" + strconv.Itoa(len(args)+1)
	args = append(args, limit)
	return s.listDevicesQuery(ctx, query, args...)
}

func (s *Store) listDevicesQuery(ctx context.Context, query string, args ...any) ([]domain.Device, error) {
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.Device, 0)
	for rows.Next() {
		var d domain.Device
		var state string
		if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CurrentCN, &state, &d.Note, &d.ConfigReady, &d.LastSeenAt, &d.CreatedAt, &d.PolicyRevision); err != nil {
			return nil, err
		}
		d.State = domain.DeviceState(state)
		result = append(result, d)
	}
	return result, rows.Err()
}

func (s *Store) CreateDevice(ctx context.Context, d domain.Device) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if d.UserID != nil {
		if _, err := tx.ExecContext(ctx, "SELECT id FROM users WHERE id = $1 FOR UPDATE", *d.UserID); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM devices WHERE user_id = $1 AND deleted_at IS NULL", *d.UserID).Scan(&count); err != nil {
			return err
		}
		if count >= 3 {
			return fmt.Errorf("device quota exceeded")
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO devices(id, user_id, name, platform, current_cn, state, note, config_ready) VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8)", d.ID, d.UserID, d.Name, d.Platform, d.CurrentCN, d.State, d.Note, d.ConfigReady); err != nil {
		return err
	}
	err = tx.Commit()
	return err
}

func (s *Store) FindDevice(ctx context.Context, id uuid.UUID) (domain.Device, error) {
	var d domain.Device
	var state string
	err := s.DB.QueryRowContext(ctx, "SELECT id, user_id, name, platform, COALESCE(current_cn,''), state, note, config_ready, last_seen_at, created_at, active_routing_policy_revision_id FROM devices WHERE id = $1 AND deleted_at IS NULL", id).Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CurrentCN, &state, &d.Note, &d.ConfigReady, &d.LastSeenAt, &d.CreatedAt, &d.PolicyRevision)
	if err != nil {
		return domain.Device{}, err
	}
	d.State = domain.DeviceState(state)
	return d, nil
}

func (s *Store) SetDeviceState(ctx context.Context, id uuid.UUID, state domain.DeviceState) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE devices SET state = $2, disabled_at = CASE WHEN $2 = 'disabled' THEN now() ELSE NULL END WHERE id = $1 AND deleted_at IS NULL", id, state)
	if err != nil {
		return err
	}
	if state == domain.DeviceDisabled {
		return s.DisableVpnCredentialsForDevice(ctx, id)
	}
	return nil
}

func (s *Store) GetOperation(ctx context.Context, id uuid.UUID) (domain.Operation, error) {
	var o domain.Operation
	var result []byte
	if err := s.DB.QueryRowContext(ctx, "SELECT id, type, target_type, target_id, state, request_id, current_step, attempts, COALESCE(error_code,''), COALESCE(error_message,''), result, created_at, updated_at FROM operations WHERE id = $1", id).Scan(&o.ID, &o.Type, &o.TargetType, &o.TargetID, &o.State, &o.RequestID, &o.CurrentStep, &o.Attempts, &o.ErrorCode, &o.ErrorMessage, &result, &o.CreatedAt, &o.UpdatedAt); err != nil {
		return domain.Operation{}, err
	}
	if len(result) > 0 {
		_ = json.Unmarshal(result, &o.Result)
	}
	o.Steps, _ = s.listOperationSteps(ctx, id)
	return o, nil
}

func (s *Store) CreateOperation(ctx context.Context, o domain.Operation, idempotencyKey string, actorID *uuid.UUID) error {
	return s.CreateOperationWithInput(ctx, o, idempotencyKey, actorID, nil)
}

func (s *Store) CreateOperationWithInput(ctx context.Context, o domain.Operation, idempotencyKey string, actorID *uuid.UUID, input any) error {
	request := json.RawMessage("{}")
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return err
		}
		request = encoded
	}
	result, _ := json.Marshal(o.Result)
	_, err := s.DB.ExecContext(ctx, "INSERT INTO operations(id, idempotency_key, type, target_type, target_id, state, actor_id, request_id, input, result, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,now(),now())", o.ID, idempotencyKey, o.Type, o.TargetType, o.TargetID, o.State, actorID, o.RequestID, request, result)
	return err
}

func (s *Store) FindOperationByIdempotencyKey(ctx context.Context, key string) (domain.Operation, error) {
	var o domain.Operation
	var result []byte
	err := s.DB.QueryRowContext(ctx, "SELECT id, type, target_type, target_id, state, request_id, current_step, attempts, COALESCE(error_code,''), COALESCE(error_message,''), result, created_at, updated_at FROM operations WHERE idempotency_key = $1", key).Scan(&o.ID, &o.Type, &o.TargetType, &o.TargetID, &o.State, &o.RequestID, &o.CurrentStep, &o.Attempts, &o.ErrorCode, &o.ErrorMessage, &result, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return domain.Operation{}, err
	}
	if len(result) > 0 {
		_ = json.Unmarshal(result, &o.Result)
	}
	return o, nil
}

func (s *Store) listOperationSteps(ctx context.Context, operationID uuid.UUID) ([]domain.OperationStep, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT step_index, name, state, started_at, finished_at, detail, result FROM operation_steps WHERE operation_id = $1 ORDER BY step_index`, operationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	steps := make([]domain.OperationStep, 0)
	for rows.Next() {
		var step domain.OperationStep
		var result []byte
		if err := rows.Scan(&step.Index, &step.Name, &step.State, &step.StartedAt, &step.FinishedAt, &step.Detail, &result); err != nil {
			return nil, err
		}
		if len(result) > 0 {
			_ = json.Unmarshal(result, &step.Result)
		}
		steps = append(steps, step)
	}
	return steps, rows.Err()
}

func (s *Store) UpdateOperation(ctx context.Context, id uuid.UUID, state string, step int, errCode, errMessage string, result any) error {
	body, _ := json.Marshal(result)
	_, err := s.DB.ExecContext(ctx, "UPDATE operations SET state = $2, current_step = $3, lease_until = CASE WHEN $2 IN ('succeeded','failed','rolled_back','partially_failed','manual_recovery_required','cancelled') THEN NULL ELSE lease_until END, error_code = NULLIF($4,''), error_message = NULLIF($5,''), result = $6, updated_at = now() WHERE id = $1", id, state, step, errCode, errMessage, body)
	return err
}

func (s *Store) InsertAudit(ctx context.Context, actorID *uuid.UUID, action, targetType string, targetID *uuid.UUID, requestID, source, result string, diff any) error {
	body, _ := json.Marshal(diff)
	_, err := s.DB.ExecContext(ctx, "INSERT INTO audit_events(id, actor_id, action, target_type, target_id, request_id, source, result, diff) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)", uuid.New(), actorID, action, targetType, targetID, requestID, source, result, body)
	return err
}

// ListAuditEvents returns recent audit events joined with the actor username.
type AuditEvent struct {
	ID         uuid.UUID  `json:"id"`
	Actor      *uuid.UUID `json:"actor_id,omitempty"`
	ActorName  string     `json:"actor"`
	Action     string     `json:"action"`
	TargetType string     `json:"target_type"`
	TargetID   *uuid.UUID `json:"target_id,omitempty"`
	RequestID  string     `json:"request_id"`
	Source     string     `json:"source"`
	Result     string     `json:"result"`
	Diff       any        `json:"diff,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

func (s *Store) ListAuditEvents(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT e.id, e.actor_id, COALESCE(u.username, ''), e.action, e.target_type, e.target_id,
		       e.request_id, e.source, e.result, e.diff, e.created_at
		FROM audit_events e LEFT JOIN users u ON u.id = e.actor_id
		ORDER BY e.created_at DESC, e.id DESC LIMIT $1`, limit)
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

// ListOperations returns the newest operations, optionally filtered by type.
func (s *Store) ListOperations(ctx context.Context, limit int) ([]domain.Operation, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, type, target_type, target_id, state, request_id, current_step, attempts,
		       COALESCE(error_code,''), COALESCE(error_message,''), result, created_at, updated_at
		FROM operations ORDER BY created_at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.Operation, 0)
	for rows.Next() {
		var op domain.Operation
		var resultBody []byte
		if err := rows.Scan(&op.ID, &op.Type, &op.TargetType, &op.TargetID, &op.State, &op.RequestID, &op.CurrentStep, &op.Attempts, &op.ErrorCode, &op.ErrorMessage, &resultBody, &op.CreatedAt, &op.UpdatedAt); err != nil {
			return nil, err
		}
		if len(resultBody) > 0 {
			_ = json.Unmarshal(resultBody, &op.Result)
		}
		result = append(result, op)
	}
	return result, rows.Err()
}

func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// ExpiringAccounts returns accounts whose validity window has passed. The
// worker uses this to disable accounts and revoke every certificate they own.
func (s *Store) ExpiringAccounts(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id FROM users
		WHERE state IN ('active', 'first_login', 'expiring')
		  AND valid_until IS NOT NULL AND valid_until <= now()
		ORDER BY valid_until, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}

// DeviceCertificates returns active or expiring certificates owned by a user.
func (s *Store) DeviceCertificates(ctx context.Context, userID uuid.UUID) ([]domain.Certificate, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.id, c.device_id, c.common_name, c.serial, c.fingerprint, c.state,
			c.not_before, c.not_after, c.issued_at, c.renewed_from_id, c.revoked_at,
			c.issued_policy_revision_id, c.config_ready, c.operation_id, c.metadata
		FROM certificates c JOIN devices d ON d.id = c.device_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
			AND c.state IN ('valid', 'expiring', 'expired')
		ORDER BY c.issued_at, c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.Certificate, 0)
	for rows.Next() {
		var cert domain.Certificate
		var state string
		var metadata []byte
		if err := rows.Scan(&cert.ID, &cert.DeviceID, &cert.CommonName, &cert.Serial,
			&cert.Fingerprint, &state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt,
			&cert.RenewedFromID, &cert.RevokedAt, &cert.IssuedPolicyRevisionID,
			&cert.ConfigReady, &cert.OperationID, &metadata); err != nil {
			return nil, err
		}
		cert.State = domain.CertificateState(state)
		_ = metadata
		result = append(result, cert)
	}
	return result, rows.Err()
}

// ActiveSessionsForUser returns open sessions belonging to a user's devices.
func (s *Store) ActiveSessionsForUser(ctx context.Context, userID uuid.UUID) ([]VPNSession, error) {
	return s.ListUserSessions(ctx, userID, 100)
}

// SetDeviceStateForUser disables all non-deleted devices owned by a user. It is
// used when an account's validity period has ended.
func (s *Store) SetDeviceStateForUser(ctx context.Context, userID uuid.UUID, state domain.DeviceState) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE devices SET state = $2, disabled_at = CASE WHEN $2 = 'disabled' THEN now() ELSE NULL END,
			config_ready = CASE WHEN $2 = 'disabled' THEN false ELSE config_ready END
		WHERE user_id = $1 AND deleted_at IS NULL`, userID, state)
	if err != nil {
		return err
	}
	if state == domain.DeviceDisabled {
		return s.DisableVpnCredentialsForUser(ctx, userID)
	}
	return nil
}
