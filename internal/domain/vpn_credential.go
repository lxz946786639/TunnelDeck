package domain

import (
	"time"

	"github.com/google/uuid"
)

// CertificateVpnCredential is the certificate-level second authentication factor for
// OpenVPN connections. The client certificate remains mandatory and the
// credential only supplements it; it is never written into client profiles.
// One certificate owns at most one credential row.
type CertificateVpnCredential struct {
	ID                       uuid.UUID  `json:"id"`
	CertificateID                 uuid.UUID  `json:"certificate_id"`
	Username                 string     `json:"username"`
	PasswordHash             string     `json:"-"`
	InitialPasswordEncrypted string     `json:"-"`
	Mode                     string     `json:"mode"`
	Enabled                  bool       `json:"enabled"`
	MustReset                bool       `json:"must_reset"`
	InitialPasswordSource    string     `json:"initial_password_source,omitempty"`
	PasswordStatus           string     `json:"password_status"`
	PasswordChangedAt        *time.Time `json:"password_changed_at,omitempty"`
	FailedAttempts           int        `json:"failed_attempts"`
	LockedUntil              *time.Time `json:"locked_until,omitempty"`
	LastSuccessAt            *time.Time `json:"last_success_at,omitempty"`
	CreatedAt                time.Time  `json:"created_at"`
	UpdatedAt                time.Time  `json:"updated_at"`
}

// VpnCredentialState summarizes the authentication posture of one certificate
// credential for administrative and portal display. No hash or secret value
// is ever included.
type VpnCredentialState struct {
	Exists                bool       `json:"exists"`
	CertificateID              uuid.UUID  `json:"certificate_id"`
	Username              string     `json:"username,omitempty"`
	Mode                  string     `json:"mode,omitempty"`
	Enabled               bool       `json:"enabled"`
	MustReset             bool       `json:"must_reset"`
	InitialPasswordSource string     `json:"initial_password_source,omitempty"`
	PasswordStatus        string     `json:"password_status"`
	PasswordChangedAt     *time.Time `json:"password_changed_at,omitempty"`
	FailedAttempts        int        `json:"failed_attempts"`
	Locked                bool       `json:"locked"`
	LockedUntil           *time.Time `json:"locked_until,omitempty"`
	LastSuccessAt         *time.Time `json:"last_success_at,omitempty"`
	CreatedAt             *time.Time `json:"created_at,omitempty"`
	UpdatedAt             *time.Time `json:"updated_at,omitempty"`
}

// StateOf projects a credential row into its safe display representation.
// Missing credentials project to an empty non-existent state.
func (c CertificateVpnCredential) StateOf() VpnCredentialState {
	return VpnCredentialState{
		Exists:                true,
		CertificateID:              c.CertificateID,
		Username:              c.Username,
		Mode:                  c.Mode,
		Enabled:               c.Enabled,
		MustReset:             c.MustReset,
		InitialPasswordSource: c.InitialPasswordSource,
		PasswordStatus:        c.PasswordStatus,
		PasswordChangedAt:     c.PasswordChangedAt,
		FailedAttempts:        c.FailedAttempts,
		Locked:                c.LockedUntil != nil && c.LockedUntil.After(time.Now().UTC()),
		LockedUntil:           c.LockedUntil,
		LastSuccessAt:         c.LastSuccessAt,
		CreatedAt:             &c.CreatedAt,
		UpdatedAt:             &c.UpdatedAt,
	}
}
