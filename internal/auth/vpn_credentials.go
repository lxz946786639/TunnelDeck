package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

// VpnAuthResult carries the outcome of one VPN credential verification.
type VpnAuthResult struct {
	CertificateID string
	Username string
	// Rejected marks a credential that exists but cannot be used.
	Rejected bool
	Reason   string
}

// EncryptVpnSecret encrypts a certificate VPN password with AES-GCM using the
// dedicated credential secret. The output is self-contained and safe to store
// in the database; it is never written to operation inputs or audit records.
func (s *Service) EncryptVpnSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	key, err := s.credentialKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.RawStdEncoding.EncodeToString(sealed), nil
}

// DecryptVpnSecret reverses EncryptVpnSecret. An empty ciphertext is accepted
// for credentials that have no initial password to reveal.
func (s *Service) DecryptVpnSecret(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	key, err := s.credentialKey()
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	raw, err := base64.RawStdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", fmt.Errorf("vpn credential ciphertext is invalid: %w", err)
	}
	if len(raw) < aead.NonceSize() {
		return "", errors.New("vpn credential ciphertext is too short")
	}
	nonce, body := raw[:aead.NonceSize()], raw[aead.NonceSize():]
	plaintext, err := aead.Open(nil, nonce, body, nil)
	if err != nil {
		return "", errors.New("vpn credential ciphertext cannot be decrypted")
	}
	return string(plaintext), nil
}

// VpnCredentialConfigured reports whether VPN password encryption is ready.
func (s *Service) VpnCredentialConfigured() bool {
	return s != nil && strings.TrimSpace(s.Config.VpnCredentialSecret) != ""
}

func (s *Service) credentialKey() ([]byte, error) {
	secret := s.Config.VpnCredentialSecret
	if secret == "" {
		return nil, errors.New("TUNNELDECK_VPN_CREDENTIAL_SECRET is required for VPN password storage")
	}
	sum := sha256.Sum256([]byte(secret))
	return sum[:], nil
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

// ResetVpnPassword generates a new password for a certificate credential, stores
// only its hash and returns the plaintext once. The credential is marked
// must_reset so the user is forced to change it on first use.
func (s *Service) ResetVpnPassword(ctx context.Context, certificateID uuid.UUID) (string, error) {
	// Ensure the row exists even when an operation was interrupted after the
	// certificate was enabled but before the credential backfill step completed.
	// Ensure never creates a usable password; it only establishes the safe
	// placeholder/must-reset state before the real hash is written below.
	if _, err := s.Store.EnsureVpnCredential(ctx, certificateID); err != nil {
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
	if _, err := s.Store.ResetVpnCredential(ctx, certificateID, hash); err != nil {
		return "", err
	}
	return password, nil
}

// SetVpnPasswordHash stores a pre-hashed administrator-supplied password.
// It deliberately accepts no plaintext and returns no plaintext.
func (s *Service) SetVpnPasswordHash(ctx context.Context, certificateID uuid.UUID, passwordHash string) (domain.CertificateVpnCredential, error) {
	return s.Store.SetVpnCredentialHash(ctx, certificateID, passwordHash)
}

// VerifyVpnAuth performs the full second-factor check for an OpenVPN
// connection: username lookup, certificate state, credential state, lock state,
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
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "credential_disabled"}, nil
	}
	if cred.PasswordStatus == "uninitialized" || cred.PasswordHash == "" {
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "credential_uninitialized"}, nil
	}
	certificate, err := s.Store.FindCertificateAsset(ctx, cred.CertificateID)
	if err != nil {
		return VpnAuthResult{Rejected: true, Reason: "certificate_not_found"}, nil
	}
	if certificate.State == domain.CertificateAssetDisabled || certificate.State == domain.CertificateAssetDeleted {
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "certificate_disabled"}, nil
	}
	if commonName == "" || certificate.CurrentCN == "" || certificate.CurrentCN != commonName {
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "certificate_cn_mismatch"}, nil
	}
	cert, err := s.Store.FindCertificateByCN(ctx, commonName)
	if err != nil || cert.CertificateID != cred.CertificateID || !cert.ConfigReady || (cert.State != domain.CertificateValid && cert.State != domain.CertificateExpiring) {
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "certificate_not_ready"}, nil
	}
	if cred.LockedUntil != nil && cred.LockedUntil.After(time.Now().UTC()) {
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "credential_locked"}, nil
	}
	if !s.VerifyPassword(cred.PasswordHash, password) {
		settings := s.Store.SystemSettingsValue()
		_ = s.Store.RecordVpnAuthFailure(ctx, cred.CertificateID, settings.VpnAuthFailLimit, settings.VpnAuthLock())
		return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username, Rejected: true, Reason: "password_mismatch"}, nil
	}
	if err := s.Store.RecordVpnAuthSuccess(ctx, cred.CertificateID); err != nil {
		return VpnAuthResult{}, err
	}
	return VpnAuthResult{CertificateID: cred.CertificateID.String(), Username: cred.Username}, nil
}
