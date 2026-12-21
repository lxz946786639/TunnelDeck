package domain

import (
	"testing"
	"time"
)

func TestCanDeleteDevice(t *testing.T) {
	past := time.Now().UTC().Add(-time.Hour)
	future := time.Now().UTC().Add(time.Hour)
	cases := []struct {
		name    string
		cert    *DeviceCertificateBrief
		allowed bool
	}{
		{"unissued", nil, true},
		{"expired", &DeviceCertificateBrief{State: CertificateExpired, NotAfter: &past}, true},
		{"revoked", &DeviceCertificateBrief{State: CertificateRevoked, NotAfter: &future}, true},
		{"valid", &DeviceCertificateBrief{State: CertificateValid, NotAfter: &future}, false},
		{"expiring", &DeviceCertificateBrief{State: CertificateExpiring, NotAfter: &future}, false},
		{"valid with expired timestamp", &DeviceCertificateBrief{State: CertificateValid, NotAfter: &past}, true},
		{"valid without timestamp", &DeviceCertificateBrief{State: CertificateValid}, false},
		{"pending", &DeviceCertificateBrief{State: CertificatePending, NotAfter: &future}, false},
		{"revoking", &DeviceCertificateBrief{State: CertificateRevoking, NotAfter: &future}, false},
		{"failed", &DeviceCertificateBrief{State: CertificateFailed, NotAfter: &past}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CanDeleteDevice(tc.cert, time.Now().UTC())
			if got.Allowed != tc.allowed {
				t.Fatalf("allowed=%v, want %v (%+v)", got.Allowed, tc.allowed, got)
			}
		})
	}
}
