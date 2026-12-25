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
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"

	"tunneldeck-openvpn/internal/domain"
)

var ErrOperationLeaseLost = errors.New("operation lease was lost")

type Store struct {
	DB *sql.DB
	// systemSettings caches the singleton policy row for hot paths. It is
	// refreshed after every save and primed during API startup.
	systemSettings *atomic.Pointer[SystemSettings]
}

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
	row := s.DB.QueryRowContext(ctx, "SELECT id, username, display_name, source, verified, real_name, role, account_type, state, valid_from, valid_until, temporary, note, password_hash, must_change_password, created_at, updated_at, onboarding_completed_at FROM users WHERE username = $1 AND deleted_at IS NULL", username)
	var u domain.User
	var passwordHash, role, state string
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Source, &u.Verified, &u.RealName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &passwordHash, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt, &u.OnboardingCompletedAt); err != nil {
		return domain.User{}, "", err
	}
	u.Role, u.State = domain.Role(role), domain.AccountState(state)
	return u, passwordHash, nil
}

func (s *Store) FindUser(ctx context.Context, id uuid.UUID) (domain.User, error) {
	row := s.DB.QueryRowContext(ctx, "SELECT id, username, display_name, source, verified, real_name, role, account_type, state, valid_from, valid_until, temporary, note, must_change_password, created_at, updated_at, onboarding_completed_at, deleted_state IS NOT NULL FROM users WHERE id = $1 AND deleted_at IS NULL", id)
	var u domain.User
	var role, state string
	if err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Source, &u.Verified, &u.RealName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt, &u.OnboardingCompletedAt, &u.DeletePending); err != nil {
		return domain.User{}, err
	}
	u.Role, u.State = domain.Role(role), domain.AccountState(state)
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context, limit int) ([]domain.User, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id, username, display_name, source, verified, real_name, role, account_type, state, valid_from, valid_until, temporary, note, must_change_password, created_at, updated_at, onboarding_completed_at, deleted_state IS NOT NULL FROM users WHERE deleted_at IS NULL ORDER BY created_at DESC, id DESC LIMIT $1", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.User, 0)
	for rows.Next() {
		var u domain.User
		var role, state string
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Source, &u.Verified, &u.RealName, &role, &u.AccountType, &state, &u.ValidFrom, &u.ValidUntil, &u.Temporary, &u.Note, &u.MustChangePassword, &u.CreatedAt, &u.UpdatedAt, &u.OnboardingCompletedAt, &u.DeletePending); err != nil {
			return nil, err
		}
		u.Role, u.State = domain.Role(role), domain.AccountState(state)
		result = append(result, u)
	}
	return result, rows.Err()
}

func (s *Store) CreateUser(ctx context.Context, u domain.User, passwordHash string) error {
	if u.Source == "" {
		u.Source = "manual"
	}
	_, err := s.DB.ExecContext(ctx, "INSERT INTO users(id, username, display_name, source, verified, real_name, role, account_type, state, valid_from, valid_until, temporary, note, password_hash, must_change_password) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)", u.ID, u.Username, u.DisplayName, u.Source, u.Verified, u.RealName, u.Role, u.AccountType, u.State, u.ValidFrom, u.ValidUntil, u.Temporary, u.Note, passwordHash, u.MustChangePassword)
	return err
}

func (s *Store) SetUserState(ctx context.Context, id uuid.UUID, state domain.AccountState) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET state = $2, deleted_state = CASE WHEN $2 = 'disabled' THEN deleted_state ELSE NULL END, updated_at = now() WHERE id = $1 AND deleted_at IS NULL", id, state)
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
func (s *Store) UpdateUserAccount(ctx context.Context, id uuid.UUID, displayName string, role domain.Role, validUntil *time.Time, note, realName string, verified bool) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET display_name = $2, role = $3, valid_until = $4, note = $5, real_name = $6, verified = $7, updated_at = now() WHERE id = $1", id, displayName, role, validUntil, note, realName, verified)
	return err
}

// UpdateUserDisplayName changes only the display name. Role, validity and note
// stay untouched; password rotation goes through SetPassword.
func (s *Store) UpdateUserDisplayName(ctx context.Context, id uuid.UUID, displayName string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET display_name = $2, updated_at = now() WHERE id = $1 AND deleted_at IS NULL", id, displayName)
	return err
}

// CountActiveAdmins counts enabled admin accounts, used to protect the last
// administrator from being disabled or demoted.
func (s *Store) CountActiveAdmins(ctx context.Context) (int, error) {
	var count int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role = 'admin' AND state IN ('active', 'first_login')").Scan(&count)
	return count, err
}

func (s *Store) CountOwnedCertificateAssets(ctx context.Context, userID uuid.UUID) (int, error) {
	return s.countOwnedCertificates(ctx, s.DB, userID, "normal", nil, nil)
}

func (s *Store) CountOwnedCertificateAssetsForType(ctx context.Context, userID uuid.UUID, certType string) (int, error) {
	if certType != "temp" {
		certType = "normal"
	}
	return s.countOwnedCertificates(ctx, s.DB, userID, certType, nil, nil)
}

func (s *Store) CountOwnedCertificateAssetsForTypeExcludingCertificate(ctx context.Context, userID uuid.UUID, certType string, excludeCertificate uuid.UUID) (int, error) {
	if certType != "temp" {
		certType = "normal"
	}
	return s.countOwnedCertificates(ctx, s.DB, userID, certType, nil, &excludeCertificate)
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// countOwnedCertificatesTx counts certificates and pending delivery requests of
// one type. Queries run on the caller's transaction so user-row locking makes
// the quota check concurrency-safe. excludeRequest excludes a request being
// approved or superseded; excludeCertificate excludes a certificate being renewed.
func (s *Store) countOwnedCertificatesTx(ctx context.Context, tx *sql.Tx, userID uuid.UUID, certType string, excludeRequest *uuid.UUID, excludeCertificate *uuid.UUID) (int, error) {
	return s.countOwnedCertificates(ctx, tx, userID, certType, excludeRequest, excludeCertificate)
}

func (s *Store) countOwnedCertificates(ctx context.Context, db queryRower, userID uuid.UUID, certType string, excludeRequest *uuid.UUID, excludeCertificate *uuid.UUID) (int, error) {
	var count int
	if certType == "temp" {
		err := db.QueryRowContext(ctx, `
			SELECT
			  (SELECT COUNT(*) FROM certificates
			   WHERE user_id=$1 AND deleted_at IS NULL AND certificate_type='temp'
			     AND state IN ('pending','active','expiring','expired')
			     AND ($3::uuid IS NULL OR id<>$3)) +
			  (SELECT COUNT(*) FROM certificate_requests r
			   WHERE r.user_id=$1 AND r.certificate_type='temp'
			     AND r.state IN ('pending','approved') AND r.credential_delivery_ready=false
			     AND ($2::uuid IS NULL OR r.id<>$2)
			     AND ($3::uuid IS NULL OR r.certificate_id IS NULL OR r.certificate_id<>$3)
			     AND (r.certificate_id IS NULL OR EXISTS (
			       SELECT 1 FROM certificates c WHERE c.id=r.certificate_id AND c.deleted_at IS NULL)))`,
			userID, excludeRequest, excludeCertificate).Scan(&count)
		return count, err
	}
	err := db.QueryRowContext(ctx, `
		SELECT
		  (SELECT COUNT(*) FROM certificates
		   WHERE user_id=$1 AND deleted_at IS NULL AND certificate_type='normal'
		     AND state IN ('pending','active','expiring')
		     AND ($3::uuid IS NULL OR id<>$3)) +
		  (SELECT COUNT(*) FROM certificate_requests r
		   WHERE r.user_id=$1 AND r.certificate_type='normal' AND r.kind='new_certificate'
		     AND r.state='pending' AND ($2::uuid IS NULL OR r.id<>$2))`,
		userID, excludeRequest, excludeCertificate).Scan(&count)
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

// ValidateSession verifies a cookie token without extending its idle window.
// Long-lived streams use this for periodic reauthorization.
func (s *Store) ValidateSession(ctx context.Context, token string, idleDuration time.Duration) (uuid.UUID, uuid.UUID, string, time.Time, error) {
	tokenHash := sha256.Sum256([]byte(token))
	var sessionID, userID uuid.UUID
	var csrfHash []byte
	var idle, absolute time.Time
	if err := s.DB.QueryRowContext(ctx, "SELECT id, user_id, csrf_hash, idle_expires_at, absolute_expires_at FROM auth_sessions WHERE token_hash = $1 AND revoked_at IS NULL", tokenHash[:]).Scan(&sessionID, &userID, &csrfHash, &idle, &absolute); err != nil {
		return uuid.Nil, uuid.Nil, "", time.Time{}, err
	}
	if time.Now().UTC().After(idle) || time.Now().UTC().After(absolute) {
		_ = s.RevokeSession(ctx, sessionID)
		return uuid.Nil, uuid.Nil, "", time.Time{}, sql.ErrNoRows
	}
	return sessionID, userID, hex.EncodeToString(csrfHash), absolute, nil
}

func (s *Store) FindSession(ctx context.Context, token string, idleDuration time.Duration) (uuid.UUID, uuid.UUID, string, error) {
	sessionID, userID, csrf, absolute, err := s.ValidateSession(ctx, token, idleDuration)
	if err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	now := time.Now().UTC()
	nextIdle := now.Add(idleDuration)
	if nextIdle.After(absolute) {
		nextIdle = absolute
	}
	if _, err := s.DB.ExecContext(ctx, "UPDATE auth_sessions SET last_seen_at = now(), idle_expires_at = $2 WHERE id = $1", sessionID, nextIdle); err != nil {
		return uuid.Nil, uuid.Nil, "", err
	}
	return sessionID, userID, csrf, nil
}

func (s *Store) RevokeSession(ctx context.Context, id uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at = now() WHERE id = $1", id)
	return err
}

func (s *Store) RevokeUserSessions(ctx context.Context, userID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE auth_sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL", userID)
	return err
}

func (s *Store) ListCertificateAssets(ctx context.Context, userID *uuid.UUID, limit int) ([]domain.CertificateAsset, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query, args := "SELECT d.id, d.user_id, d.name, d.platform, COALESCE(d.current_cn,''), d.certificate_type, d.state, d.device_description, d.note, d.config_ready, d.last_seen_at, d.created_at, d.active_routing_policy_revision_id, p.mode, p.route_cidrs, p.dns_servers, p.bypass_dhcp, p.inherited, p.source, c.id, c.serial, c.state, c.not_after, c.config_ready, v.id, v.certificate_id, v.username, v.mode, v.enabled, v.must_reset, v.initial_password_source, v.password_status, v.password_changed_at, v.failed_attempts, v.locked_until, v.last_success_at, v.created_at, v.updated_at FROM certificates d LEFT JOIN LATERAL (SELECT id, serial, state, not_after, config_ready FROM certificate_versions WHERE certificate_id = d.id ORDER BY issued_at DESC, id DESC LIMIT 1) c ON true LEFT JOIN routing_policy_revisions p ON p.id = d.active_routing_policy_revision_id LEFT JOIN certificate_vpn_credentials v ON v.certificate_id = d.id WHERE d.deleted_at IS NULL ORDER BY d.created_at DESC LIMIT $1", []any{limit}
	if userID != nil {
		query = "SELECT d.id, d.user_id, d.name, d.platform, COALESCE(d.current_cn,''), d.certificate_type, d.state, d.device_description, d.note, d.config_ready, d.last_seen_at, d.created_at, d.active_routing_policy_revision_id, p.mode, p.route_cidrs, p.dns_servers, p.bypass_dhcp, p.inherited, p.source, c.id, c.serial, c.state, c.not_after, c.config_ready, v.id, v.certificate_id, v.username, v.mode, v.enabled, v.must_reset, v.initial_password_source, v.password_status, v.password_changed_at, v.failed_attempts, v.locked_until, v.last_success_at, v.created_at, v.updated_at FROM certificates d LEFT JOIN LATERAL (SELECT id, serial, state, not_after, config_ready FROM certificate_versions WHERE certificate_id = d.id ORDER BY issued_at DESC, id DESC LIMIT 1) c ON true LEFT JOIN routing_policy_revisions p ON p.id = d.active_routing_policy_revision_id LEFT JOIN certificate_vpn_credentials v ON v.certificate_id = d.id WHERE d.deleted_at IS NULL AND d.user_id = $1 ORDER BY d.created_at DESC LIMIT $2"
		args = []any{*userID, limit}
	}
	return s.listCertificateAssetsQuery(ctx, query, args...)
}

func (s *Store) ListCertificateAssetsAfter(ctx context.Context, userID *uuid.UUID, after time.Time, afterID uuid.UUID, limit int) ([]domain.CertificateAsset, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := "SELECT d.id, d.user_id, d.name, d.platform, COALESCE(d.current_cn,''), d.certificate_type, d.state, d.device_description, d.note, d.config_ready, d.last_seen_at, d.created_at, d.active_routing_policy_revision_id, p.mode, p.route_cidrs, p.dns_servers, p.bypass_dhcp, p.inherited, p.source, c.id, c.serial, c.state, c.not_after, c.config_ready, v.id, v.certificate_id, v.username, v.mode, v.enabled, v.must_reset, v.initial_password_source, v.password_status, v.password_changed_at, v.failed_attempts, v.locked_until, v.last_success_at, v.created_at, v.updated_at FROM certificates d LEFT JOIN LATERAL (SELECT id, serial, state, not_after, config_ready FROM certificate_versions WHERE certificate_id = d.id ORDER BY issued_at DESC, id DESC LIMIT 1) c ON true LEFT JOIN routing_policy_revisions p ON p.id = d.active_routing_policy_revision_id LEFT JOIN certificate_vpn_credentials v ON v.certificate_id = d.id WHERE d.deleted_at IS NULL AND (d.created_at, d.id) < ($1, $2)"
	args := []any{after, afterID}
	if userID != nil {
		query += " AND user_id = $3"
		args = append(args, *userID)
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT $" + strconv.Itoa(len(args)+1)
	args = append(args, limit)
	return s.listCertificateAssetsQuery(ctx, query, args...)
}

func (s *Store) listCertificateAssetsQuery(ctx context.Context, query string, args ...any) ([]domain.CertificateAsset, error) {
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.CertificateAsset, 0)
	for rows.Next() {
		d, err := scanCertificateAssetWithExtras(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

// scanCertificateAssetWithExtras scans one row produced by the certificate list queries:
// the core certificate columns plus the latest certificate projection and the
// VPN credential state. CertificateVersion and credential columns are nullable
// (LEFT JOIN) and project to nil pointers when absent.
func scanCertificateAssetWithExtras(rows *sql.Rows) (domain.CertificateAsset, error) {
	var d domain.CertificateAsset
	var state string
	var certID sql.NullString
	var certSerial sql.NullString
	var certState sql.NullString
	var certNotAfter sql.NullTime
	var certConfigReady sql.NullBool
	var credID sql.NullString
	var credCertificateID sql.NullString
	var credUsername sql.NullString
	var credMode sql.NullString
	var credEnabled sql.NullBool
	var credMustReset sql.NullBool
	var credInitialSource sql.NullString
	var credPasswordStatus sql.NullString
	var credPasswordChangedAt sql.NullTime
	var credFailed sql.NullInt64
	var credLockedUntil sql.NullTime
	var credLastSuccess sql.NullTime
	var credCreatedAt sql.NullTime
	var credUpdatedAt sql.NullTime
	var polMode sql.NullString
	var polRoutes []byte
	var polDNS []byte
	var polBypassDHCP sql.NullBool
	var polInherited sql.NullBool
	var polSource sql.NullString
	if err := rows.Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CurrentCN, &d.CertificateType, &state, &d.DeviceDescription, &d.Note, &d.ConfigReady, &d.LastSeenAt, &d.CreatedAt, &d.PolicyRevision, &polMode, &polRoutes, &polDNS, &polBypassDHCP, &polInherited, &polSource,
		&certID, &certSerial, &certState, &certNotAfter, &certConfigReady,
		&credID, &credCertificateID, &credUsername, &credMode, &credEnabled, &credMustReset, &credInitialSource, &credPasswordStatus, &credPasswordChangedAt, &credFailed, &credLockedUntil, &credLastSuccess, &credCreatedAt, &credUpdatedAt); err != nil {
		return domain.CertificateAsset{}, err
	}
	d.State = domain.CertificateAssetState(state)
	if certID.Valid {
		brief := domain.CertificateVersionBrief{ConfigReady: certConfigReady.Bool}
		if id, err := uuid.Parse(certID.String); err == nil {
			brief.ID = id
		}
		brief.Serial = certSerial.String
		if certState.Valid {
			brief.State = domain.CertificateState(certState.String)
		}
		if certNotAfter.Valid {
			brief.NotAfter = &certNotAfter.Time
		}
		d.CertificateVersion = &brief
	}
	if polMode.Valid {
		policy := domain.CertificatePolicyBrief{Mode: domain.PolicyMode(polMode.String), Source: domain.PolicySource(polSource.String), BypassDHCP: polBypassDHCP.Bool, Inherited: polInherited.Bool}
		_ = json.Unmarshal(polRoutes, &policy.RouteCIDRs)
		_ = json.Unmarshal(polDNS, &policy.DNSServers)
		d.Policy = &policy
	}
	if credID.Valid {
		cred := domain.CertificateVpnCredential{Mode: credMode.String, Enabled: credEnabled.Bool, MustReset: credMustReset.Bool, InitialPasswordSource: credInitialSource.String, PasswordStatus: credPasswordStatus.String}
		if id, err := uuid.Parse(credID.String); err == nil {
			cred.ID = id
		}
		if certificateID, err := uuid.Parse(credCertificateID.String); err == nil {
			cred.CertificateID = certificateID
		}
		cred.Username = credUsername.String
		cred.FailedAttempts = int(credFailed.Int64)
		if credPasswordChangedAt.Valid {
			cred.PasswordChangedAt = &credPasswordChangedAt.Time
		}
		if credLockedUntil.Valid {
			cred.LockedUntil = &credLockedUntil.Time
		}
		if credLastSuccess.Valid {
			cred.LastSuccessAt = &credLastSuccess.Time
		}
		if credCreatedAt.Valid {
			cred.CreatedAt = credCreatedAt.Time
		}
		if credUpdatedAt.Valid {
			cred.UpdatedAt = credUpdatedAt.Time
		}
		state := cred.StateOf()
		d.VpnCredential = &state
	}
	return d, nil
}

func (s *Store) FindCertificateAsset(ctx context.Context, id uuid.UUID) (domain.CertificateAsset, error) {
	var d domain.CertificateAsset
	var state string
	err := s.DB.QueryRowContext(ctx, "SELECT id, user_id, name, platform, COALESCE(current_cn,''), certificate_type, state, device_description, note, config_ready, last_seen_at, created_at, active_routing_policy_revision_id FROM certificates WHERE id = $1 AND deleted_at IS NULL", id).Scan(&d.ID, &d.UserID, &d.Name, &d.Platform, &d.CurrentCN, &d.CertificateType, &state, &d.DeviceDescription, &d.Note, &d.ConfigReady, &d.LastSeenAt, &d.CreatedAt, &d.PolicyRevision)
	if err != nil {
		return domain.CertificateAsset{}, err
	}
	d.State = domain.CertificateAssetState(state)
	if err := s.attachLatestCertificateBrief(ctx, &d); err != nil {
		return domain.CertificateAsset{}, err
	}
	return d, nil
}

// attachLatestCertificateBrief fills CertificateAsset.CertificateVersion with the newest
// certificate projection (same selection as the certificate list lateral join),
// so single-certificate fetches carry the same certificate state the list rows do.
func (s *Store) attachLatestCertificateBrief(ctx context.Context, d *domain.CertificateAsset) error {
	var (
		certID          string
		certSerial      string
		certState       string
		certNotAfter    sql.NullTime
		certConfigReady sql.NullBool
	)
	err := s.DB.QueryRowContext(ctx, `
		SELECT id, serial, state, not_after, config_ready
		FROM certificate_versions WHERE certificate_id = $1
		ORDER BY issued_at DESC, id DESC LIMIT 1`,
		d.ID).
		Scan(&certID, &certSerial, &certState, &certNotAfter, &certConfigReady)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	brief := domain.CertificateVersionBrief{ConfigReady: certConfigReady.Bool, Serial: certSerial, State: domain.CertificateState(certState)}
	if id, err := uuid.Parse(certID); err == nil {
		brief.ID = id
	}
	if certNotAfter.Valid {
		brief.NotAfter = &certNotAfter.Time
	}
	d.CertificateVersion = &brief
	return nil
}

func (s *Store) SetCertificateAssetState(ctx context.Context, id uuid.UUID, state domain.CertificateAssetState) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE certificates SET state = $2, disabled_at = CASE WHEN $2 = 'disabled' THEN now() ELSE NULL END WHERE id = $1 AND deleted_at IS NULL", id, state)
	if err != nil {
		return err
	}
	if state == domain.CertificateAssetDisabled {
		return s.DisableVpnCredentialsForCertificateAsset(ctx, id)
	}
	return nil
}

func (s *Store) GetOperation(ctx context.Context, id uuid.UUID) (domain.Operation, error) {
	var o domain.Operation
	var result []byte
	var display operationDisplayScan
	if err := s.DB.QueryRowContext(ctx, "SELECT operations.id, operations.type, operations.target_type, operations.target_id, operations.state, operations.request_id, operations.current_step, operations.attempts, COALESCE(operations.error_code,''), COALESCE(operations.error_message,''), operations.result, operations.created_at, operations.updated_at"+operationDisplayColumns+" FROM operations"+operationDisplayJoin+" WHERE operations.id = $1", id).Scan(
		&o.ID, &o.Type, &o.TargetType, &o.TargetID, &o.State, &o.RequestID, &o.CurrentStep, &o.Attempts, &o.ErrorCode, &o.ErrorMessage, &result, &o.CreatedAt, &o.UpdatedAt,
		&display.Input, &display.Actor, &display.TargetName); err != nil {
		return domain.Operation{}, err
	}
	if len(result) > 0 {
		_ = json.Unmarshal(result, &o.Result)
	}
	applyOperationDisplay(&o, display)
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
	var display operationDisplayScan
	err := s.DB.QueryRowContext(ctx, "SELECT operations.id, operations.type, operations.target_type, operations.target_id, operations.state, operations.request_id, operations.current_step, operations.attempts, COALESCE(operations.error_code,''), COALESCE(operations.error_message,''), operations.result, operations.created_at, operations.updated_at"+operationDisplayColumns+" FROM operations"+operationDisplayJoin+" WHERE operations.idempotency_key = $1", key).Scan(
		&o.ID, &o.Type, &o.TargetType, &o.TargetID, &o.State, &o.RequestID, &o.CurrentStep, &o.Attempts, &o.ErrorCode, &o.ErrorMessage, &result, &o.CreatedAt, &o.UpdatedAt,
		&display.Input, &display.Actor, &display.TargetName)
	if err != nil {
		return domain.Operation{}, err
	}
	if len(result) > 0 {
		_ = json.Unmarshal(result, &o.Result)
	}
	applyOperationDisplay(&o, display)
	return o, nil
}

func (s *Store) FindOperation(ctx context.Context, id uuid.UUID) (domain.Operation, error) {
	var o domain.Operation
	var result []byte
	var display operationDisplayScan
	err := s.DB.QueryRowContext(ctx, `SELECT operations.id,operations.type,operations.target_type,operations.target_id,operations.state,operations.request_id,operations.current_step,operations.attempts,
  COALESCE(operations.error_code,''),COALESCE(operations.error_message,''),operations.result,operations.created_at,operations.updated_at`+operationDisplayColumns+` FROM operations`+operationDisplayJoin+` WHERE operations.id=$1`, id).Scan(
		&o.ID, &o.Type, &o.TargetType, &o.TargetID, &o.State, &o.RequestID, &o.CurrentStep, &o.Attempts, &o.ErrorCode, &o.ErrorMessage, &result, &o.CreatedAt, &o.UpdatedAt,
		&display.Input, &display.Actor, &display.TargetName)
	if err != nil {
		return domain.Operation{}, err
	}
	if len(result) > 0 {
		_ = json.Unmarshal(result, &o.Result)
	}
	applyOperationDisplay(&o, display)
	o.Steps, _ = s.listOperationSteps(ctx, id)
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

// UpdateOperationLeased writes an operation state only while the caller still
// owns the current fencing token. A zero row count means another instance has
// taken over (or the operation is no longer running).
func (s *Store) UpdateOperationLeased(ctx context.Context, id uuid.UUID, leaseToken int64, state string, step int, errCode, errMessage string, result any) error {
	body, _ := json.Marshal(result)
	res, err := s.DB.ExecContext(ctx, `UPDATE operations
		SET state = $3, current_step = $4,
		    lease_until = CASE WHEN $3 IN ('succeeded','failed','rolled_back','partially_failed','manual_recovery_required','cancelled') THEN NULL ELSE lease_until END,
		    error_code = NULLIF($5,''), error_message = NULLIF($6,''), result = $7, updated_at = now()
		WHERE id = $1 AND lease_token = $2 AND state = 'running'`, id, leaseToken, state, step, errCode, errMessage, body)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrOperationLeaseLost
	}
	return nil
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
	// ActionLabel is the Chinese label of Action for the admin audit view.
	ActionLabel string `json:"action_label,omitempty"`
	// TargetName is the human-readable display name of the target entity.
	TargetName string `json:"target_name,omitempty"`
	// OperationID links the event to the operation created under the same
	// request_id, when one exists.
	OperationID *uuid.UUID `json:"operation_id,omitempty"`
}

func (s *Store) ListAuditEvents(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+auditBaseColumns+`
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
		var display auditDisplayScan
		if err := rows.Scan(&event.ID, &event.Actor, &event.ActorName, &event.Action, &event.TargetType, &event.TargetID, &event.RequestID, &event.Source, &event.Result, &diff, &event.CreatedAt,
			&display.TargetName, &display.OperationID); err != nil {
			return nil, err
		}
		if len(diff) > 0 {
			_ = json.Unmarshal(diff, &event.Diff)
		}
		applyAuditDisplay(&event, event.Action, display)
		result = append(result, event)
	}
	return result, rows.Err()
}

// ListCertificateTimelineAuditEvents returns every audit event recorded for one
// certificate asset, either directly (target_type 'certificate') or through one
// of its certificate requests (target_type 'certificate_request'), oldest
// first. The portal and admin timeline views rely on this.
func (s *Store) ListCertificateTimelineAuditEvents(ctx context.Context, certificateID uuid.UUID) ([]AuditEvent, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+auditBaseColumns+`
		FROM audit_events e LEFT JOIN users u ON u.id = e.actor_id
		WHERE (e.target_type = 'certificate' AND e.target_id = $1)
		   OR (e.target_type = 'certificate_request' AND e.target_id IN (SELECT id FROM certificate_requests WHERE certificate_id = $1))
		ORDER BY e.created_at ASC, e.id ASC`, certificateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]AuditEvent, 0)
	for rows.Next() {
		var event AuditEvent
		var diff []byte
		var display auditDisplayScan
		if err := rows.Scan(&event.ID, &event.Actor, &event.ActorName, &event.Action, &event.TargetType, &event.TargetID, &event.RequestID, &event.Source, &event.Result, &diff, &event.CreatedAt,
			&display.TargetName, &display.OperationID); err != nil {
			return nil, err
		}
		if len(diff) > 0 {
			_ = json.Unmarshal(diff, &event.Diff)
		}
		applyAuditDisplay(&event, event.Action, display)
		result = append(result, event)
	}
	return result, rows.Err()
}

// ListCertificateTimelineOperations returns every certificate lifecycle
// operation whose target is the certificate, oldest first, including the steps
// so the timeline can render the full processing record.
func (s *Store) ListCertificateTimelineOperations(ctx context.Context, certificateID uuid.UUID) ([]domain.Operation, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id FROM operations
		WHERE type LIKE 'certificate_%' AND target_id = $1
		ORDER BY created_at ASC, id ASC`, certificateID)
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

// ActiveCertificateAssetOperation is the minimal projection needed to reject a certificate
// action while certificate lifecycle work or a delete is already queued.
type ActiveCertificateAssetOperation struct {
	ID    uuid.UUID `json:"id"`
	Type  string    `json:"type"`
	State string    `json:"state"`
}

// LatestCertificateAssetIssueOperationState returns the state of the newest
// certificate_issue operation targeting the certificate (or carrying certificate_id in
// its frozen input), or an empty string when the certificate was never submitted
// for issuance. Failed issuance tasks are terminal: the certificate keeps no
// certificate row in that case, so callers need this to tell "issuance
// failed" apart from "never issued".
func (s *Store) LatestCertificateAssetIssueOperationState(ctx context.Context, certificateID uuid.UUID) (string, error) {
	var state string
	err := s.DB.QueryRowContext(ctx, `
		SELECT state
		FROM operations
		WHERE type = 'certificate_issue'
		  AND (target_id = $1 OR input->>'certificate_id' = $1::text)
		ORDER BY created_at DESC, id DESC LIMIT 1`, certificateID).Scan(&state)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	return state, nil
}

// ListActiveCertificateAssetOperations returns unfinished certificate and certificate-delete
// operations whose target is the certificate (or whose input carries certificate_id).
func (s *Store) ListActiveCertificateAssetOperations(ctx context.Context, certificateID uuid.UUID, limit int) ([]ActiveCertificateAssetOperation, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, type, state
		FROM operations
		WHERE type IN ('certificate_issue','certificate_migrate_temp','certificate_renew','certificate_rotate','certificate_revoke','certificate_delete','user_delete')
		  AND NOT (state = ANY($2::text[]))
		  AND (target_id = $1 OR input->>'certificate_id' = $1::text OR (type = 'user_delete' AND input->>'user_id' = (SELECT user_id::text FROM certificates WHERE id=$1)))
		ORDER BY created_at DESC, id DESC LIMIT $3`, certificateID, domain.OperationTerminalStates, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ActiveCertificateAssetOperation, 0)
	for rows.Next() {
		var op ActiveCertificateAssetOperation
		if err := rows.Scan(&op.ID, &op.Type, &op.State); err != nil {
			return nil, err
		}
		result = append(result, op)
	}
	return result, rows.Err()
}

// ListOperations returns the newest operations, optionally filtered by type.
func (s *Store) ListOperations(ctx context.Context, limit int) ([]domain.Operation, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `
		SELECT operations.id, operations.type, operations.target_type, operations.target_id, operations.state, operations.request_id, operations.current_step, operations.attempts,
		       COALESCE(operations.error_code,''), COALESCE(operations.error_message,''), operations.result, operations.created_at, operations.updated_at`+operationDisplayColumns+`
		FROM operations`+operationDisplayJoin+` ORDER BY operations.created_at DESC, operations.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.Operation, 0)
	for rows.Next() {
		var op domain.Operation
		var resultBody []byte
		var display operationDisplayScan
		if err := rows.Scan(&op.ID, &op.Type, &op.TargetType, &op.TargetID, &op.State, &op.RequestID, &op.CurrentStep, &op.Attempts, &op.ErrorCode, &op.ErrorMessage, &resultBody, &op.CreatedAt, &op.UpdatedAt,
			&display.Input, &display.Actor, &display.TargetName); err != nil {
			return nil, err
		}
		if len(resultBody) > 0 {
			_ = json.Unmarshal(resultBody, &op.Result)
		}
		applyOperationDisplay(&op, display)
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

// CertificateAssetCertificates returns every certificate owned by a user whose certificate is
// not deleted, oldest first. The portal needs the revoked rows too: a certificate
// whose latest certificate was revoked must never fall back to an "issuing"
// label, and the portal shows the full certificate history.
func (s *Store) CertificateAssetCertificates(ctx context.Context, userID uuid.UUID) ([]domain.CertificateVersion, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.id, c.certificate_id, c.common_name, c.serial, c.fingerprint, c.state,
			c.not_before, c.not_after, c.issued_at, c.renewed_from_id, c.revoked_at,
			c.issued_policy_revision_id, c.config_ready, c.operation_id, c.metadata
		FROM certificate_versions c JOIN certificates d ON d.id = c.certificate_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		ORDER BY c.issued_at, c.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.CertificateVersion, 0)
	for rows.Next() {
		var cert domain.CertificateVersion
		var state string
		var metadata []byte
		if err := rows.Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial,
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

// CertificateAssetActiveCertificates returns certificate versions that can
// still affect an account's access. Superseded, revoked, and failed issuance
// rows are historical records and must not be sent through expiry revocation
// again. A failed replacement does not hide the previous usable version, so
// this intentionally filters by lifecycle state instead of taking the newest
// row across all states.
func (s *Store) CertificateAssetActiveCertificates(ctx context.Context, userID uuid.UUID) ([]domain.CertificateVersion, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT ON (c.common_name)
			c.id, c.certificate_id, c.common_name, c.serial, c.fingerprint, c.state,
			c.not_before, c.not_after, c.issued_at, c.renewed_from_id, c.revoked_at,
			c.issued_policy_revision_id, c.config_ready, c.operation_id, c.metadata
		FROM certificate_versions c
		JOIN certificates d ON d.id = c.certificate_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		  AND c.state IN ('pending','valid','expiring','expired','revoking')
		ORDER BY c.common_name, c.issued_at DESC, c.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.CertificateVersion, 0)
	for rows.Next() {
		var cert domain.CertificateVersion
		var state string
		var metadata []byte
		if err := rows.Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial,
			&cert.Fingerprint, &state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt,
			&cert.RenewedFromID, &cert.RevokedAt, &cert.IssuedPolicyRevisionID,
			&cert.ConfigReady, &cert.OperationID, &metadata); err != nil {
			return nil, err
		}
		cert.State = domain.CertificateState(state)
		cert.Metadata = CertificateVersionMetadata(metadata)
		result = append(result, cert)
	}
	return result, rows.Err()
}

// CertificateVersionMetadata decodes the JSONB metadata column of one
// certificate version (purpose, fixed_ip, renewed_from_cn, ...).
func CertificateVersionMetadata(metadata []byte) map[string]any {
	result := map[string]any{}
	if len(metadata) > 0 {
		_ = json.Unmarshal(metadata, &result)
	}
	return result
}

// CertificateAssetCertificatesForCertificateAsset returns every certificate row for one certificate,
// newest first, including revoked history. The portal uses it to explain a
// revoked certificate instead of falling back to an "issuing" label.
func (s *Store) CertificateAssetCertificatesForCertificateAsset(ctx context.Context, certificateID uuid.UUID) ([]domain.CertificateVersion, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT id, certificate_id, common_name, serial, fingerprint, state,
			not_before, not_after, issued_at, renewed_from_id, revoked_at,
			issued_policy_revision_id, config_ready, operation_id, metadata
		FROM certificate_versions WHERE certificate_id = $1
		ORDER BY issued_at DESC, id DESC`, certificateID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.CertificateVersion, 0)
	for rows.Next() {
		var cert domain.CertificateVersion
		var state string
		var metadata []byte
		if err := rows.Scan(&cert.ID, &cert.CertificateID, &cert.CommonName, &cert.Serial,
			&cert.Fingerprint, &state, &cert.NotBefore, &cert.NotAfter, &cert.IssuedAt,
			&cert.RenewedFromID, &cert.RevokedAt, &cert.IssuedPolicyRevisionID,
			&cert.ConfigReady, &cert.OperationID, &metadata); err != nil {
			return nil, err
		}
		cert.State = domain.CertificateState(state)
		cert.Metadata = CertificateVersionMetadata(metadata)
		result = append(result, cert)
	}
	return result, rows.Err()
}

// ActiveSessionsForUser returns open sessions belonging to a user's certificates.
func (s *Store) ActiveSessionsForUser(ctx context.Context, userID uuid.UUID) ([]VPNSession, error) {
	return s.ListUserSessions(ctx, userID, 100)
}

// SetCertificateAssetStateForUser disables all non-deleted certificates owned by a user. It is
// used when an account's validity period has ended.
func (s *Store) SetCertificateAssetStateForUser(ctx context.Context, userID uuid.UUID, state domain.CertificateAssetState) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificates SET state = $2, disabled_at = CASE WHEN $2 = 'disabled' THEN now() ELSE NULL END,
			config_ready = CASE WHEN $2 = 'disabled' THEN false ELSE config_ready END
		WHERE user_id = $1 AND deleted_at IS NULL`, userID, state)
	if err != nil {
		return err
	}
	if state == domain.CertificateAssetDisabled {
		return s.DisableVpnCredentialsForUser(ctx, userID)
	}
	return nil
}
