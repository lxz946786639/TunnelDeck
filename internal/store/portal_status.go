package store

import (
	"ovpn-admin/internal/domain"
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
// explain a device that is being taken out of service.
const certificateIssueOperation = "certificate_issue"

// DeriveDeviceCertStatus derives the portal certificate state for one device.
//
// Rules:
//   - A device that already has a certificate is never "issuing": the latest
//     certificate row wins (revoked, expired, expiring, valid, failed).
//   - A device without a certificate is "issuing" only while a certificate
//     issuance task is live; a pending device (submitted, waiting for
//     approval) is "pending", otherwise it is "unissued".
//   - A device whose latest issuance task ended in a terminal failure keeps
//     no certificate row, so it is "failed" (issuance failed) rather than
//     "unissued" (never issued). issueState carries the latest
//     certificate_issue operation state; empty means never submitted.
//   - A disabled device without a certificate is "disabled"; a failed device
//     without a certificate is "failed"; a rejected device is "rejected".
func DeriveDeviceCertStatus(device domain.Device, ops []ActiveDeviceOperation, issueState string) domain.DevicePortalStatus {
	status := domain.DevicePortalStatus{CertStatus: CertStatusUnissued}
	if device.Certificate != nil {
		switch device.Certificate.State {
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
			// the device has a certificate record, so the portal must not
			// claim a fresh issuance is in progress.
			status.CertStatus = CertStatusFailed
		}
		return status
	}
	switch device.State {
	case domain.DeviceFailed:
		status.CertStatus = CertStatusFailed
	case domain.DeviceDisabled:
		status.CertStatus = CertStatusDisabled
	case domain.DeviceRejected:
		status.CertStatus = CertStatusRejected
		return status
	case domain.DevicePending:
		// A pending device with a live issuance task is being issued;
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
	// device: it failed issuance, it was never issued. A live task or retry in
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

// PortalRequestDisplayState derives the state the portal shows for a device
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

// DeviceHasLiveOperation reports whether any live operation of the given kinds
// targets the device. It gates portal actions and request progress labels.
func DeviceHasLiveOperation(ops []ActiveDeviceOperation, kinds ...string) bool {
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
