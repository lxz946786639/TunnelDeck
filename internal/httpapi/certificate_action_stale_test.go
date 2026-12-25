package httpapi

import (
	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
	"testing"
)

func TestLifecycleRequiresExpectedCurrentVersion(t *testing.T) {
	old, current := uuid.New(), uuid.New()
	if certificateVersionIsCurrent(old, domain.CertificateVersion{ID: current}) {
		t.Fatal("stale version must conflict")
	}
	if !certificateVersionIsCurrent(current, domain.CertificateVersion{ID: current}) {
		t.Fatal("current version should pass")
	}
	if certificateVersionIsCurrent(uuid.Nil, domain.CertificateVersion{ID: current}) {
		t.Fatal("missing version must not pass")
	}
}
