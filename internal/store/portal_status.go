package store

import (
	"tunneldeck-openvpn/internal/domain"
)

const (
	CertStatusValid    = "valid"
	CertStatusExpiring = "expiring"
	CertStatusExpired  = "expired"
	CertStatusRevoked  = "revoked"
	CertStatusFailed   = "failed"
	CertStatusIssuing  = "issuing"
	CertStatusUnissued = "unissued"
	CertStatusPending  = "pending"
	CertStatusDisabled = "disabled"
	CertStatusRejected = "rejected"
)

// certificateIssueOperation is the operation type that produces a new client
// certificate. Revoke operations are tracked separately so the portal can
// explain a certificate that is being taken out of service.
const certificateIssueOperation = "certificate_issue"

// DeriveCertificateAssetCertStatus derives the portal certificate state for one certificate.
//
// Rules:
//   - A certificate that already has a certificate is never "issuing": the latest
//     certificate row wins (revoked, expired, expiring, valid, failed).
//   - A certificate without a certificate is "issuing" only while a certificate
//     issuance task is live; a pending certificate (submitted, waiting for
//     approval) is "pending", otherwise it is "unissued".
//   - A certificate whose latest issuance task ended in a terminal failure keeps
//     no certificate row, so it is "failed" (issuance failed) rather than
//     "unissued" (never issued). issueState carries the latest
//     certificate_issue operation state; empty means never submitted.
//   - A disabled certificate without a certificate is "disabled"; a failed certificate
//     without a certificate is "failed"; a rejected certificate is "rejected".
func DeriveCertificateAssetCertStatus(certificate domain.CertificateAsset, ops []ActiveCertificateAssetOperation, issueState string) domain.CertificatePortalStatus {
	status := domain.CertificatePortalStatus{CertStatus: CertStatusUnissued}
	if certificate.CertificateVersion != nil {
		switch certificate.CertificateVersion.State {
		case domain.CertificateRevoked:
			status.CertStatus = CertStatusRevoked
		case domain.CertificateExpired:
			status.CertStatus = CertStatusExpired
		case domain.CertificateExpiring:
			status.CertStatus = CertStatusExpiring
		case domain.CertificateValid:
			status.CertStatus = CertStatusValid
		default:
			// pending/revoking/failed rows still block the "issuing" label:
			// the certificate has a certificate record, so the portal must not
			// claim a fresh issuance is in progress.
			status.CertStatus = CertStatusFailed
		}
		return status
	}
	switch certificate.State {
	case domain.CertificateAssetFailed:
		status.CertStatus = CertStatusFailed
	case domain.CertificateAssetDisabled:
		status.CertStatus = CertStatusDisabled
	case domain.CertificateAssetRejected:
		status.CertStatus = CertStatusRejected
		return status
	case domain.CertificateAssetPending:
		// A pending certificate with a live issuance task is being issued;
		// otherwise it waits for administrator review.
		status.CertStatus = CertStatusPending
	}
	liveIssue := false
	for _, op := range ops {
		if op.Type == certificateIssueOperation {
			liveIssue = true
			status.Issuing = true
			status.CertStatus = CertStatusIssuing
		}
	}
	// A terminal issuance failure is the newest fact about a certificate-less
	// certificate: it failed issuance, it was never issued. A live task or retry in
	// progress wins over the stale failure.
	if !liveIssue {
		switch issueState {
		case "failed", "partially_failed", "rolled_back", "manual_recovery_required", "cancelled":
			status.CertStatus = CertStatusFailed
		}
	}
	return status
}

// Request display states for the portal. These are derived server-side from
// the request state and the issuance task state, so revealing the one-time
// password never changes the displayed state.
const (
	RequestDisplayPending      = "pending"
	RequestDisplayApproved     = "approved"
	RequestDisplayIssuing      = "issuing"
	RequestDisplayCompleted    = "completed"
	RequestDisplayIssueFailed  = "issue_failed"
	RequestDisplayRejected     = "rejected"
)

// PortalRequestDisplayState derives the state the portal shows for a certificate
// request. Only the issuance task state decides "issuing" versus "completed":
// an approved request whose issuance task succeeded is completed even when the
// one-time password has not been revealed yet (or was revealed and consumed).
//
//	state                issueOpState            display
//	pending              *                       pending
//	rejected             *                       rejected
//	approved             queued/running/rollback_running  issuing
//	approved             succeeded               completed
//	approved             failed/partially_failed/rolled_back/
//	                     manual_recovery_required/cancelled  issue_failed
//	approved             (no task)               approved
func PortalRequestDisplayState(state string, issueOpState string) string {
	switch state {
	case "pending":
		return RequestDisplayPending
	case "rejected":
		return RequestDisplayRejected
	case "failed":
		return RequestDisplayIssueFailed
	case "approved":
	default:
		return state
	}
	switch issueOpState {
	case "queued", "running", "rollback_running":
		return RequestDisplayIssuing
	case "succeeded":
		return RequestDisplayCompleted
	case "failed", "partially_failed", "rolled_back", "manual_recovery_required", "cancelled":
		return RequestDisplayIssueFailed
	case "":
		return RequestDisplayApproved
	default:
		return RequestDisplayApproved
	}
}

// CertificateAssetHasLiveOperation reports whether any live operation of the given kinds
// targets the certificate. It gates portal actions and request progress labels.
func CertificateAssetHasLiveOperation(ops []ActiveCertificateAssetOperation, kinds ...string) bool {
	wanted := make(map[string]bool, len(kinds))
	for _, kind := range kinds {
		wanted[kind] = true
	}
	for _, op := range ops {
		if wanted[op.Type] {
			return true
		}
	}
	return false
}
