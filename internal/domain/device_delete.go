package domain

import "time"

// CertificateAssetDeleteEligibility describes whether a certificate can enter the delete
// queue. Expired and revoked certificates are considered cleared; pending,
// revoking, failed and any unexpired valid/expiring certificate block delete.
type CertificateAssetDeleteEligibility struct {
	Allowed   bool
	Reason    string
	CertState CertificateState
	NotAfter  *time.Time
}

// CanDeleteCertificateAsset applies the strict delete gate shared by API and worker.
// A nil certificate means the certificate has never been issued and is deletable.
func CanDeleteCertificateAsset(cert *CertificateVersionBrief, now time.Time) CertificateAssetDeleteEligibility {
	if cert == nil {
		return CertificateAssetDeleteEligibility{Allowed: true}
	}
	result := CertificateAssetDeleteEligibility{CertState: cert.State, NotAfter: cert.NotAfter}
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
