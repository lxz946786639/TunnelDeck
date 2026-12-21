package store

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
)

// TestDeriveDeviceCertStatus covers the portal status rules: a device with an
// existing usable certificate is never reported as "issuing", a revoked latest
// certificate disables the device, and "issuing" only applies to a device that
// has no certificate while a live issuance operation is queued.
func TestDeriveDeviceCertStatus(t *testing.T) {
	notAfter := time.Now().UTC().Add(24 * time.Hour)
	cases := []struct {
		name       string
		cert       *domain.DeviceCertificateBrief
		state      domain.DeviceState
		ops        []ActiveDeviceOperation
		issueState string
		want       string
		issuing    bool
	}{
		{
			name:  "valid certificate wins over live operations",
			cert:  &domain.DeviceCertificateBrief{State: domain.CertificateValid, NotAfter: &notAfter},
			state: domain.DeviceActive,
			ops: []ActiveDeviceOperation{
				{Type: "certificate_issue", State: "running"},
				{Type: "certificate_revoke", State: "queued"},
			},
			want: CertStatusValid,
		},
		{
			name:  "revoked certificate disables the device",
			cert:  &domain.DeviceCertificateBrief{State: domain.CertificateRevoked},
			state: domain.DeviceDisabled,
			want:  CertStatusRevoked,
		},
		{
			name:    "pending device without certificate but live issuance",
			cert:    nil,
			state:   domain.DevicePending,
			ops:     []ActiveDeviceOperation{{Type: "certificate_issue", State: "queued"}},
			want:    CertStatusIssuing,
			issuing: true,
		},
		{
			name:  "pending device without certificate and no live task waits for review",
			cert:  nil,
			state: domain.DevicePending,
			want:  CertStatusPending,
		},
		{
			name:  "rejected application device stays rejected",
			cert:  nil,
			state: domain.DeviceRejected,
			want:  CertStatusRejected,
		},
		{
			name:  "rejected device cannot be relabelled as issuing",
			cert:  nil,
			state: domain.DeviceRejected,
			ops:   []ActiveDeviceOperation{{Type: "certificate_issue", State: "running"}},
			want:  CertStatusRejected,
		},
		{
			name:  "disabled device without certificate",
			cert:  nil,
			state: domain.DeviceDisabled,
			want:  CertStatusDisabled,
		},
		{
			name:  "failed device without certificate",
			cert:  nil,
			state: domain.DeviceFailed,
			want:  CertStatusFailed,
		},
		{
			name:  "revoking certificate row blocks issuing label",
			cert:  &domain.DeviceCertificateBrief{State: domain.CertificateRevoking},
			state: domain.DeviceActive,
			want:  CertStatusFailed,
		},
		{
			name:       "pending device whose latest issue task failed shows failed",
			cert:       nil,
			state:      domain.DevicePending,
			issueState: "failed",
			want:       CertStatusFailed,
		},
		{
			name:       "partially failed issue task shows failed",
			cert:       nil,
			state:      domain.DevicePending,
			issueState: "partially_failed",
			want:       CertStatusFailed,
		},
		{
			name:       "rolled back issue task shows failed",
			cert:       nil,
			state:      domain.DevicePending,
			issueState: "rolled_back",
			want:       CertStatusFailed,
		},
		{
			name:       "manual recovery issue task shows failed",
			cert:       nil,
			state:      domain.DevicePending,
			issueState: "manual_recovery_required",
			want:       CertStatusFailed,
		},
		{
			name:       "cancelled issue task shows failed",
			cert:       nil,
			state:      domain.DevicePending,
			issueState: "cancelled",
			want:       CertStatusFailed,
		},
		{
			name:       "live issue task wins over stale failed task",
			cert:       nil,
			state:      domain.DevicePending,
			ops:        []ActiveDeviceOperation{{Type: "certificate_issue", State: "running"}},
			issueState: "failed",
			want:       CertStatusIssuing,
			issuing:    true,
		},
		{
			name:       "successful issue task without certificate row stays unissued",
			cert:       nil,
			state:      domain.DevicePending,
			issueState: "succeeded",
			want:       CertStatusPending,
		},
		{
			name:       "certificate row wins over failed issue task",
			cert:       &domain.DeviceCertificateBrief{State: domain.CertificateValid},
			state:      domain.DeviceActive,
			issueState: "failed",
			want:       CertStatusValid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			device := domain.Device{ID: uuid.New(), State: tc.state}
			if tc.cert != nil {
				device.Certificate = tc.cert
			}
			status := DeriveDeviceCertStatus(device, tc.ops, tc.issueState)
			if status.CertStatus != tc.want {
				t.Fatalf("cert status = %q, want %q", status.CertStatus, tc.want)
			}
			if status.Issuing != tc.issuing {
				t.Fatalf("issuing = %v, want %v", status.Issuing, tc.issuing)
			}
		})
	}
}

// TestPortalRequestDisplayState verifies the portal display state is derived
// from the issuance task, never from credential-delivery flags: revealing the
// one-time password consumes the delivery ciphertext but must not flip a
// completed request back to "issuing".
func TestPortalRequestDisplayState(t *testing.T) {
	cases := []struct {
		name    string
		state   string
		opState string
		want    string
	}{
		{"pending waits for review", "pending", "", RequestDisplayPending},
		{"pending with stale task still pending", "pending", "succeeded", RequestDisplayPending},
		{"rejected stays rejected", "rejected", "", RequestDisplayRejected},
		{"approved without task waits for issuance", "approved", "", RequestDisplayApproved},
		{"approved queued task is issuing", "approved", "queued", RequestDisplayIssuing},
		{"approved running task is issuing", "approved", "running", RequestDisplayIssuing},
		{"approved rollback task is issuing", "approved", "rollback_running", RequestDisplayIssuing},
		{"approved succeeded task is completed", "approved", "succeeded", RequestDisplayCompleted},
		{"completed stays completed after reveal", "approved", "succeeded", RequestDisplayCompleted},
		{"approved failed task is issue_failed", "approved", "failed", RequestDisplayIssueFailed},
		{"approved partially failed task is issue_failed", "approved", "partially_failed", RequestDisplayIssueFailed},
		{"approved rolled back task is issue_failed", "approved", "rolled_back", RequestDisplayIssueFailed},
		{"approved manual recovery task is issue_failed", "approved", "manual_recovery_required", RequestDisplayIssueFailed},
		{"approved cancelled task is issue_failed", "approved", "cancelled", RequestDisplayIssueFailed},
		{"failed request shows issue_failed", "failed", "", RequestDisplayIssueFailed},
		{"unknown state passes through", "whatever", "", "whatever"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PortalRequestDisplayState(tc.state, tc.opState); got != tc.want {
				t.Fatalf("PortalRequestDisplayState(%q, %q) = %q, want %q", tc.state, tc.opState, got, tc.want)
			}
		})
	}
}

// TestDeviceHasLiveOperation documents the operation gating used by the portal.
func TestDeviceHasLiveOperation(t *testing.T) {
	ops := []ActiveDeviceOperation{
		{Type: "certificate_issue", State: "running"},
		{Type: "certificate_revoke", State: "queued"},
	}
	if !DeviceHasLiveOperation(ops, "certificate_issue") {
		t.Fatal("expected live issue operation to match")
	}
	if !DeviceHasLiveOperation(ops, "certificate_revoke", "device_delete") {
		t.Fatal("expected live revoke operation to match")
	}
	if DeviceHasLiveOperation(ops, "device_delete") {
		t.Fatal("device_delete must not match certificate operations")
	}
	if DeviceHasLiveOperation(nil, "certificate_issue") {
		t.Fatal("no operations must not match")
	}
}
