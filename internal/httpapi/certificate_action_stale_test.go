package httpapi

import (
	"github.com/google/uuid"
	"ovpn-admin/internal/domain"
	"testing"
)

func TestLifecycleTargetIDUsesActiveCertificate(t *testing.T) {
	stale := uuid.New()
	active := uuid.New()
	if got := lifecycleTargetID(stale, domain.Certificate{ID: active}); got != active {
		t.Fatalf("expected active id %s, got %s", active, got)
	}
	if got := lifecycleTargetID(stale, domain.Certificate{}); got != stale {
		t.Fatalf("expected requested id when active id is empty, got %s", got)
	}
}
