package domain

import "time"

// DeviceDeleteEligibility describes whether a device can enter the delete
// queue. Expired and revoked certificates are considered cleared; pending,
// revoking, failed and any unexpired valid/expiring certificate block delete.
type DeviceDeleteEligibility struct {
	Allowed   bool
	Reason    string
	CertState CertificateState
	NotAfter  *time.Time
}

// CanDeleteDevice applies the strict delete gate shared by API and worker.
// A nil certificate means the device has never been issued and is deletable.
func CanDeleteDevice(cert *DeviceCertificateBrief, now time.Time) DeviceDeleteEligibility {
	if cert == nil {
		return DeviceDeleteEligibility{Allowed: true}
	}
	result := DeviceDeleteEligibility{CertState: cert.State, NotAfter: cert.NotAfter}
	switch cert.State {
	case CertificateExpired, CertificateRevoked:
		result.Allowed = true
	case CertificateValid, CertificateExpiring:
		// A stale valid/expiring row whose not_after has passed is treated as
		// expired; a missing not_after is still active and blocks deletion.
		if cert.NotAfter != nil && cert.NotAfter.Before(now) {
			result.Allowed = true
		} else {
			result.Reason = "active_certificate"
		}
	default:
		result.Reason = "active_certificate"
	}
	return result
}
