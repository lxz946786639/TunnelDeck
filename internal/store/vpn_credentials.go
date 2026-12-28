package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// generateUnusableHash returns a random placeholder hash that can never match
// a real password. CertificateAssets backfilled by the migration carry this hash until
// an administrator resets the credential, so they are rejected by the VPN
// authentication path until then.
func generateUnusableHash() string {
	salt := make([]byte, 16)
	key := make([]byte, 32)
	_, _ = rand.Read(salt)
	_, _ = rand.Read(key)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=2$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

var (
	// ErrVpnCredentialNotFound marks a missing credential row.
	ErrVpnCredentialNotFound = errors.New("vpn credential not found")
	// ErrVpnCredentialLocked marks a credential that is temporarily locked.
	ErrVpnCredentialLocked = errors.New("vpn credential locked")
	// ErrVpnCredentialDisabled marks a credential or certificate that is disabled.
	ErrVpnCredentialDisabled = errors.New("vpn credential disabled")
)

// buildVpnUsernameForCertificate composes the readable VPN username for a
// certificate:
//   - user-applied certificate: "<userLogin>"          (e.g. linxiuzi)
//   - standalone:               "<certificateName>"    (e.g. PC01)
//   - temporary:                "<certificateName>"    (the name already carries the login)
//
// CertificateAsset names are free text and are used as-is; only surrounding
// whitespace is trimmed so the username stays stable and recognizable.
func buildVpnUsernameForCertificate(certificateType, name, userLogin string) string {
	if certificateType == "temp" {
		// Temporary certificate names already contain the owning username and
		// the "-temp-" marker; use the name as-is so the VPN username matches
		// the certificate name instead of duplicating the login prefix.
		return strings.TrimSpace(name)
	}
	if login := strings.TrimSpace(userLogin); login != "" {
		// User-applied certificates authenticate with the owner's login name
		// so the VPN username stays short and memorable; the certificate name
		// is only part of the username for standalone certificates.
		return login
	}
	return strings.TrimSpace(name)
}

// VpnUsernameForCertificateAsset derives the readable VPN username for a certificate and
// makes it collision-safe against the UNIQUE username constraint. When the
// preferred base name is already taken by a different certificate, a short certificate
// UUID suffix is appended so each certificate keeps a stable, unique username.
func (s *Store) VpnUsernameForCertificateAsset(ctx context.Context, certificateID uuid.UUID) (string, error) {
	certificate, err := s.FindCertificateAsset(ctx, certificateID)
	if err != nil {
		return "", err
	}
	base := buildVpnUsernameForCertificate(certificate.CertificateType, certificate.Name, "")
	if certificate.UserID != nil && certificate.CertificateType != "temp" {
		user, err := s.FindUser(ctx, *certificate.UserID)
		if err != nil {
			return "", err
		}
		base = buildVpnUsernameForCertificate(certificate.CertificateType, certificate.Name, user.Username)
	}

	var holder uuid.UUID
	row := s.DB.QueryRowContext(ctx,
		"SELECT certificate_id FROM certificate_vpn_credentials WHERE username = $1", base)
	switch err := row.Scan(&holder); {
	case errors.Is(err, sql.ErrNoRows):
		return base, nil
	case err != nil:
		return "", err
	case holder == certificateID:
		return base, nil
	}

	// Base name is owned by another certificate: disambiguate with a UUID suffix.
	suffix := strings.ReplaceAll(certificateID.String(), "-", "")
	if len(suffix) > 8 {
		suffix = suffix[:8]
	}
	return base + "-" + suffix, nil
}

const vpnCredentialColumns = `id, certificate_id, username, password_hash, mode, enabled, must_reset,
	initial_password_encrypted, initial_password_source, password_status, password_changed_at,
	failed_attempts, locked_until, last_success_at, created_at, updated_at`

// UpsertVpnCredential creates or refreshes the credential row for a certificate.
// When passwordHash is empty the existing hash is preserved; when it is
// non-empty the row is (re)set to that hash. New rows always start enabled
// with must_reset=true so the administrator must generate a real password.
func (s *Store) UpsertVpnCredential(ctx context.Context, certificateID uuid.UUID, username string, passwordHash string, mode string) (domain.CertificateVpnCredential, error) {
	if mode == "" {
		mode = "password"
	}
	row := s.DB.QueryRowContext(ctx, `
		INSERT INTO certificate_vpn_credentials(id, certificate_id, username, password_hash, mode, enabled, must_reset, initial_password_source, password_status)
		VALUES ($1, $2, $3, $4, $5, true, true, $7, $8)
		ON CONFLICT (certificate_id) DO UPDATE SET
			username = EXCLUDED.username,
			password_hash = CASE WHEN $6 THEN EXCLUDED.password_hash ELSE certificate_vpn_credentials.password_hash END,
			mode = EXCLUDED.mode,
			updated_at = now()
		RETURNING `+vpnCredentialColumns,
		uuid.New(), certificateID, username, passwordHash, mode, passwordHash != "", "auto", "uninitialized")
	return scanVpnCredential(row)
}

// SetVpnCredentialHash writes an administrator-supplied password hash without
// ever accepting or returning the plaintext password.
func (s *Store) SetVpnCredentialHash(ctx context.Context, certificateID uuid.UUID, passwordHash string) (domain.CertificateVpnCredential, error) {
	if _, err := s.EnsureVpnCredential(ctx, certificateID); err != nil {
		return domain.CertificateVpnCredential{}, err
	}
	return s.ResetVpnCredential(ctx, certificateID, passwordHash)
}

// EnsureVpnCredential creates the credential row for a certificate when it is
// missing, or refreshes its username. It never produces or returns a
// plaintext password: new rows keep an unusable placeholder hash and
// must_reset=true until an administrator resets the credential. The reset
// path (ResetVpnCredential) is the only way to obtain a usable password.
func (s *Store) EnsureVpnCredential(ctx context.Context, certificateID uuid.UUID) (domain.CertificateVpnCredential, error) {
	username, err := s.VpnUsernameForCertificateAsset(ctx, certificateID)
	if err != nil {
		return domain.CertificateVpnCredential{}, err
	}
	return s.UpsertVpnCredential(ctx, certificateID, username, "", "password")
}

// ResetVpnCredential stores a new password hash for the certificate credential,
// clears the lock state and marks the credential as must-reset. The plaintext
// password is returned only to the caller of this request and is never
// persisted or logged.
func (s *Store) ResetVpnCredential(ctx context.Context, certificateID uuid.UUID, passwordHash string) (domain.CertificateVpnCredential, error) {
	row := s.DB.QueryRowContext(ctx, `
		UPDATE certificate_vpn_credentials
		SET password_hash = $2, must_reset = true, failed_attempts = 0, locked_until = NULL, updated_at = now()
		WHERE certificate_id = $1
		RETURNING `+vpnCredentialColumns,
		certificateID, passwordHash)
	cred, err := scanVpnCredential(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CertificateVpnCredential{}, ErrVpnCredentialNotFound
	}
	return cred, err
}

// FindVpnCredentialByCertificateAsset returns the credential row for a certificate.
func (s *Store) FindVpnCredentialByCertificateAsset(ctx context.Context, certificateID uuid.UUID) (domain.CertificateVpnCredential, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT `+vpnCredentialColumns+` FROM certificate_vpn_credentials WHERE certificate_id = $1`, certificateID)
	cred, err := scanVpnCredential(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CertificateVpnCredential{}, ErrVpnCredentialNotFound
	}
	return cred, err
}

// FindVpnCredentialByUsername returns the credential row for a VPN username.
func (s *Store) FindVpnCredentialByUsername(ctx context.Context, username string) (domain.CertificateVpnCredential, error) {
	row := s.DB.QueryRowContext(ctx, `
		SELECT `+vpnCredentialColumns+` FROM certificate_vpn_credentials WHERE username = $1`, username)
	cred, err := scanVpnCredential(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.CertificateVpnCredential{}, ErrVpnCredentialNotFound
	}
	return cred, err
}

// SetVpnCredentialEnabled enables or disables the credential for a certificate.
func (s *Store) SetVpnCredentialEnabled(ctx context.Context, certificateID uuid.UUID, enabled bool) error {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials SET enabled = $2, updated_at = now() WHERE certificate_id = $1`,
		certificateID, enabled)
	if err != nil {
		return err
	}
	return requireOneRow(result)
}

// UnlockVpnCredential clears the lock state and failure counter.
func (s *Store) UnlockVpnCredential(ctx context.Context, certificateID uuid.UUID) error {
	result, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials
		SET locked_until = NULL, failed_attempts = 0, updated_at = now()
		WHERE certificate_id = $1`, certificateID)
	if err != nil {
		return err
	}
	return requireOneRow(result)
}

// RecordVpnAuthSuccess marks a successful authentication: failure counter and
// lock are cleared, last_success_at is updated, and the certificate's
// last_seen_at advances because a successful authentication is the first step
// of every VPN connection. The timestamp guard keeps out-of-order updates
// from rewinding a newer value.
func (s *Store) RecordVpnAuthSuccess(ctx context.Context, certificateID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials
		SET failed_attempts = 0, locked_until = NULL, last_success_at = now(), updated_at = now()
		WHERE certificate_id = $1`, certificateID)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `
		UPDATE certificates SET last_seen_at = now()
		WHERE id = $1 AND (last_seen_at IS NULL OR last_seen_at < now())`, certificateID)
	return err
}

// RecordVpnAuthFailure increments the failure counter and, when the threshold
// is reached, locks the credential until now + lockDuration.
func (s *Store) RecordVpnAuthFailure(ctx context.Context, certificateID uuid.UUID, threshold int, lockDuration time.Duration) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials
		SET failed_attempts = failed_attempts + 1,
			locked_until = CASE WHEN failed_attempts + 1 >= $2 THEN now() + make_interval(secs => $3) ELSE locked_until END,
			updated_at = now()
		WHERE certificate_id = $1`,
		certificateID, threshold, int(lockDuration.Seconds()))
	return err
}

// DisableVpnCredentialsForCertificateAsset disables the credential when a certificate is
// disabled or deleted.
func (s *Store) DisableVpnCredentialsForCertificateAsset(ctx context.Context, certificateID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials SET enabled = false, updated_at = now() WHERE certificate_id = $1`, certificateID)
	return err
}

// DisableVpnCredentialsForUser disables credentials for all certificates owned by
// a user, used when the account expires or is disabled.
func (s *Store) DisableVpnCredentialsForUser(ctx context.Context, userID uuid.UUID) error {
	_, err := s.DB.ExecContext(ctx, `
		UPDATE certificate_vpn_credentials SET enabled = false, updated_at = now()
		WHERE certificate_id IN (SELECT id FROM certificates WHERE user_id = $1 AND deleted_at IS NULL)`, userID)
	return err
}

// ListVpnCredentialStates returns the safe display state for every credential
// owned by a user. CertificateAssets without a credential row are omitted.
func (s *Store) ListVpnCredentialStates(ctx context.Context, userID uuid.UUID) ([]domain.VpnCredentialState, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.id, c.certificate_id, c.username, c.mode, c.enabled, c.must_reset,
			c.initial_password_encrypted, c.initial_password_source, c.password_status, c.password_changed_at,
			c.failed_attempts, c.locked_until, c.last_success_at, c.created_at, c.updated_at
		FROM certificate_vpn_credentials c
		JOIN certificates d ON d.id = c.certificate_id
		WHERE d.user_id = $1 AND d.deleted_at IS NULL
		ORDER BY d.created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.VpnCredentialState, 0)
	for rows.Next() {
		var cred domain.CertificateVpnCredential
		if err := rows.Scan(&cred.ID, &cred.CertificateID, &cred.Username, &cred.Mode, &cred.Enabled,
			&cred.MustReset, &cred.InitialPasswordEncrypted, &cred.InitialPasswordSource, &cred.PasswordStatus, &cred.PasswordChangedAt,
			&cred.FailedAttempts, &cred.LockedUntil, &cred.LastSuccessAt,
			&cred.CreatedAt, &cred.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, cred.StateOf())
	}
	return result, rows.Err()
}

func scanVpnCredential(row *sql.Row) (domain.CertificateVpnCredential, error) {
	var cred domain.CertificateVpnCredential
	var passwordHash string
	err := row.Scan(&cred.ID, &cred.CertificateID, &cred.Username, &passwordHash, &cred.Mode, &cred.Enabled,
		&cred.MustReset, &cred.InitialPasswordEncrypted, &cred.InitialPasswordSource, &cred.PasswordStatus, &cred.PasswordChangedAt,
		&cred.FailedAttempts, &cred.LockedUntil, &cred.LastSuccessAt, &cred.CreatedAt, &cred.UpdatedAt)
	cred.PasswordHash = passwordHash
	return cred, err
}

func requireOneRow(result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrVpnCredentialNotFound
	}
	return nil
}
