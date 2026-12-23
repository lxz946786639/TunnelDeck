package domain

import (
	"testing"
	"time"
)

func TestCanDeleteCertificateAsset(t *testing.T) {
	past := time.Now().UTC().Add(-time.Hour)
	future := time.Now().UTC().Add(time.Hour)
	cases := []struct {
		name    string
		cert    *CertificateVersionBrief
		allowed bool
	}{
		{"unissued", nil, true},
		{"expired", &CertificateVersionBrief{State: CertificateExpired, NotAfter: &past}, true},
		{"revoked", &CertificateVersionBrief{State: CertificateRevoked, NotAfter: &future}, true},
		{"valid", &CertificateVersionBrief{State: CertificateValid, NotAfter: &future}, false},
		{"expiring", &CertificateVersionBrief{State: CertificateExpiring, NotAfter: &future}, false},
		{"valid with expired timestamp", &CertificateVersionBrief{State: CertificateValid, NotAfter: &past}, true},
		{"valid without timestamp", &CertificateVersionBrief{State: CertificateValid}, false},
		{"pending", &CertificateVersionBrief{State: CertificatePending, NotAfter: &future}, false},
		{"revoking", &CertificateVersionBrief{State: CertificateRevoking, NotAfter: &future}, false},
		{"failed", &CertificateVersionBrief{State: CertificateFailed, NotAfter: &past}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CanDeleteCertificateAsset(tc.cert, time.Now().UTC())
			if got.Allowed != tc.allowed {
				t.Fatalf("allowed=%v, want %v (%+v)", got.Allowed, tc.allowed, got)
			}
		})
	}
}
