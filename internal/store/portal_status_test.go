package store

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
)

// TestDeriveCertificateAssetCertStatus covers the portal status rules: a certificate with an
// existing usable certificate is never reported as "issuing", a revoked latest
// certificate disables the certificate, and "issuing" only applies to a certificate that
// has no certificate while a live issuance operation is queued.
func TestDeriveCertificateAssetCertStatus(t *testing.T) {
	notAfter := time.Now().UTC().Add(24 * time.Hour)
	cases := []struct {
		name       string
		cert       *domain.CertificateVersionBrief
		state      domain.CertificateAssetState
		ops        []ActiveCertificateAssetOperation
		issueState string
		want       string
		issuing    bool
	}{
		{
			name:  "valid certificate wins over live operations",
			cert:  &domain.CertificateVersionBrief{State: domain.CertificateValid, NotAfter: &notAfter},
			state: domain.CertificateAssetActive,
			ops: []ActiveCertificateAssetOperation{
				{Type: "certificate_issue", State: "running"},
				{Type: "certificate_revoke", State: "queued"},
			},
			want: CertStatusValid,
		},
		{
			name:  "revoked certificate disables the certificate",
			cert:  &domain.CertificateVersionBrief{State: domain.CertificateRevoked},
			state: domain.CertificateAssetDisabled,
			want:  CertStatusRevoked,
		},
		{
			name:    "pending certificate without certificate but live issuance",
			cert:    nil,
			state:   domain.CertificateAssetPending,
			ops:     []ActiveCertificateAssetOperation{{Type: "certificate_issue", State: "queued"}},
			want:    CertStatusIssuing,
			issuing: true,
		},
		{
			name:  "pending certificate without certificate and no live task waits for review",
			cert:  nil,
			state: domain.CertificateAssetPending,
			want:  CertStatusPending,
		},
		{
			name:  "rejected application certificate stays rejected",
			cert:  nil,
			state: domain.CertificateAssetRejected,
			want:  CertStatusRejected,
		},
		{
			name:  "rejected certificate cannot be relabelled as issuing",
			cert:  nil,
			state: domain.CertificateAssetRejected,
			ops:   []ActiveCertificateAssetOperation{{Type: "certificate_issue", State: "running"}},
			want:  CertStatusRejected,
		},
		{
			name:  "disabled certificate without certificate",
			cert:  nil,
			state: domain.CertificateAssetDisabled,
			want:  CertStatusDisabled,
		},
		{
			name:  "failed certificate without certificate",
			cert:  nil,
			state: domain.CertificateAssetFailed,
			want:  CertStatusFailed,
		},
		{
			name:  "revoking certificate row blocks issuing label",
			cert:  &domain.CertificateVersionBrief{State: domain.CertificateRevoking},
			state: domain.CertificateAssetActive,
			want:  CertStatusFailed,
		},
		{
			name:       "pending certificate whose latest issue task failed shows failed",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			issueState: "failed",
			want:       CertStatusFailed,
		},
		{
			name:       "partially failed issue task shows failed",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			issueState: "partially_failed",
			want:       CertStatusFailed,
		},
		{
			name:       "rolled back issue task shows failed",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			issueState: "rolled_back",
			want:       CertStatusFailed,
		},
		{
			name:       "manual recovery issue task shows failed",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			issueState: "manual_recovery_required",
			want:       CertStatusFailed,
		},
		{
			name:       "cancelled issue task shows failed",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			issueState: "cancelled",
			want:       CertStatusFailed,
		},
		{
			name:       "live issue task wins over stale failed task",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			ops:        []ActiveCertificateAssetOperation{{Type: "certificate_issue", State: "running"}},
			issueState: "failed",
			want:       CertStatusIssuing,
			issuing:    true,
		},
		{
			name:       "successful issue task without certificate row stays unissued",
			cert:       nil,
			state:      domain.CertificateAssetPending,
			issueState: "succeeded",
			want:       CertStatusPending,
		},
		{
			name:       "certificate row wins over failed issue task",
			cert:       &domain.CertificateVersionBrief{State: domain.CertificateValid},
			state:      domain.CertificateAssetActive,
			issueState: "failed",
			want:       CertStatusValid,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			certificate := domain.CertificateAsset{ID: uuid.New(), State: tc.state}
			if tc.cert != nil {
				certificate.CertificateVersion = tc.cert
			}
			status := DeriveCertificateAssetCertStatus(certificate, tc.ops, tc.issueState)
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

// TestCertificateAssetHasLiveOperation documents the operation gating used by the portal.
func TestCertificateAssetHasLiveOperation(t *testing.T) {
	ops := []ActiveCertificateAssetOperation{
		{Type: "certificate_issue", State: "running"},
		{Type: "certificate_revoke", State: "queued"},
	}
	if !CertificateAssetHasLiveOperation(ops, "certificate_issue") {
		t.Fatal("expected live issue operation to match")
	}
	if !CertificateAssetHasLiveOperation(ops, "certificate_revoke", "certificate_delete") {
		t.Fatal("expected live revoke operation to match")
	}
	if CertificateAssetHasLiveOperation(ops, "certificate_delete") {
		t.Fatal("certificate_delete must not match certificate operations")
	}
	if CertificateAssetHasLiveOperation(nil, "certificate_issue") {
		t.Fatal("no operations must not match")
	}
}
