package auth

import (
	"context"
	"crypto/rand"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"ovpn-admin/internal/domain"
)

// VpnAuthResult carries the outcome of one VPN credential verification.
type VpnAuthResult struct {
	DeviceID string
	Username string
	// Rejected marks a credential that exists but cannot be used.
	Rejected bool
	Reason   string
}

// GenerateVpnPassword produces a rule-generated one-time password:
// "Tun-" plus a random segment from an unambiguous alphabet. The plaintext is
// returned once and never persisted by this service.
func GenerateVpnPassword() (string, error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	segments := make([]byte, 12)
	for i := range segments {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		segments[i] = alphabet[n.Int64()]
	}
	return "Tun-" + string(segments), nil
}

// ResetVpnPassword generates a new password for a device credential, stores
// only its hash and returns the plaintext once. The credential is marked
// must_reset so the user is forced to change it on first use.
func (s *Service) ResetVpnPassword(ctx context.Context, deviceID uuid.UUID) (string, error) {
	// Ensure the row exists even when an operation was interrupted after the
	// device was enabled but before the credential backfill step completed.
	// Ensure never creates a usable password; it only establishes the safe
	// placeholder/must-reset state before the real hash is written below.
	if _, err := s.Store.EnsureVpnCredential(ctx, deviceID); err != nil {
		return "", err
	}
	password, err := GenerateVpnPassword()
	if err != nil {
		return "", err
	}
	hash, err := s.HashPassword(password)
	if err != nil {
		return "", err
	}
	if _, err := s.Store.ResetVpnCredential(ctx, deviceID, hash); err != nil {
		return "", err
	}
	return password, nil
}

// VerifyVpnAuth performs the full second-factor check for an OpenVPN
// connection: username lookup, device state, credential state, lock state,
// certificate CN match and password verification. Failure reasons are
// generic; the caller logs nothing sensitive.
func (s *Service) VerifyVpnAuth(ctx context.Context, username, password, commonName string) (VpnAuthResult, error) {
	username = strings.TrimSpace(username)
	if username == "" || password == "" {
		return VpnAuthResult{Rejected: true, Reason: "missing_credentials"}, nil
	}
	cred, err := s.Store.FindVpnCredentialByUsername(ctx, username)
	if err != nil {
		return VpnAuthResult{Rejected: true, Reason: "credential_not_found"}, nil
	}
	if !cred.Enabled {
		return VpnAuthResult{DeviceID: cred.DeviceID.String(), Username: cred.Username, Rejected: true, Reason: "credential_disabled"}, nil
	}
	device, err := s.Store.FindDevice(ctx, cred.DeviceID)
	if err != nil {
		return VpnAuthResult{Rejected: true, Reason: "device_not_found"}, nil
	}
	if device.State == domain.DeviceDisabled || device.State == domain.DeviceDeleted {
		return VpnAuthResult{DeviceID: cred.DeviceID.String(), Username: cred.Username, Rejected: true, Reason: "device_disabled"}, nil
	}
	if commonName == "" || device.CurrentCN == "" || device.CurrentCN != commonName {
		return VpnAuthResult{DeviceID: cred.DeviceID.String(), Username: cred.Username, Rejected: true, Reason: "certificate_cn_mismatch"}, nil
	}
	if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now().UTC()) {
		return VpnAuthResult{DeviceID: cred.DeviceID.String(), Username: cred.Username, Rejected: true, Reason: "credential_locked"}, nil
	}
	if !s.VerifyPassword(cred.PasswordHash, password) {
		_ = s.Store.RecordVpnAuthFailure(ctx, cred.DeviceID, s.Config.VpnAuthFailLimit, s.Config.VpnAuthLock)
		return VpnAuthResult{DeviceID: cred.DeviceID.String(), Username: cred.Username, Rejected: true, Reason: "password_mismatch"}, nil
	}
	if err := s.Store.RecordVpnAuthSuccess(ctx, cred.DeviceID); err != nil {
		return VpnAuthResult{}, err
	}
	return VpnAuthResult{DeviceID: cred.DeviceID.String(), Username: cred.Username}, nil
}
