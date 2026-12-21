package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

// SetVpnCredentialInitial creates or refreshes a credential with a real
// initial password. This is the only path that allows an administrator to
// reveal the initial password later.
func (s *Store) SetVpnCredentialInitial(ctx context.Context, deviceID uuid.UUID, username, passwordHash, encryptedInitial, source string) (domain.DeviceVpnCredential, error) {
	if source == "" {
		source = "auto"
	}
	if username == "" {
		derived, err := s.VpnUsernameForDevice(ctx, deviceID)
		if err != nil {
			return domain.DeviceVpnCredential{}, err
		}
		username = derived
	}
	row := s.DB.QueryRowContext(ctx, `
		INSERT INTO device_vpn_credentials(id, device_id, username, password_hash, mode, enabled, must_reset,
			initial_password_encrypted, initial_password_source, password_status, password_changed_at)
		VALUES ($1, $2, $3, $4, 'password', true, false, $5, $6, 'initial', NULL)
		ON CONFLICT (device_id) DO UPDATE SET
			username = EXCLUDED.username,
			password_hash = EXCLUDED.password_hash,
			mode = 'password',
			enabled = true,
			must_reset = false,
			initial_password_encrypted = EXCLUDED.initial_password_encrypted,
			initial_password_source = EXCLUDED.initial_password_source,
			password_status = 'initial',
			password_changed_at = NULL,
			failed_attempts = 0,
			locked_until = NULL,
			updated_at = now()
		RETURNING `+vpnCredentialColumns,
		uuid.New(), deviceID, username, passwordHash, encryptedInitial, source)
	return scanVpnCredential(row)
}

// SetVpnCredentialChanged stores a new password hash after an administrator
// reset or user change, discarding the original initial password.
func (s *Store) SetVpnCredentialChanged(ctx context.Context, deviceID uuid.UUID, passwordHash string) (domain.DeviceVpnCredential, error) {
	row := s.DB.QueryRowContext(ctx, `
		UPDATE device_vpn_credentials
		SET password_hash = $2, must_reset = false, initial_password_encrypted = '',
			password_status = 'changed', password_changed_at = now(),
			failed_attempts = 0, locked_until = NULL, updated_at = now()
		WHERE device_id = $1
		RETURNING `+vpnCredentialColumns, deviceID, passwordHash)
	cred, err := scanVpnCredential(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeviceVpnCredential{}, ErrVpnCredentialNotFound
	}
	return cred, err
}

// FindInitialVpnPassword returns the encrypted initial password only while
// the credential is still in its initial state.
func (s *Store) FindInitialVpnPassword(ctx context.Context, deviceID uuid.UUID) (string, error) {
	var ciphertext string
	err := s.DB.QueryRowContext(ctx, `
		SELECT initial_password_encrypted FROM device_vpn_credentials
		WHERE device_id = $1 AND password_status = 'initial' AND initial_password_encrypted <> ''`, deviceID).Scan(&ciphertext)
	return ciphertext, err
}
