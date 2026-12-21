package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"ovpn-admin/internal/domain"
	"ovpn-admin/internal/store"
)

func TestWriteDeviceDeleteBlockedIncludesCertificateDetails(t *testing.T) {
	notAfter := time.Now().UTC().Add(time.Hour)
	rec := httptest.NewRecorder()
	writeDeviceDeleteBlocked(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/devices/"+uuid.NewString(), nil), domain.DeviceDeleteEligibility{
		Allowed:   false,
		Reason:    "active_certificate",
		CertState: domain.CertificateValid,
		NotAfter:  &notAfter,
	})
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d, want 409", rec.Code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "DEVICE_DELETE_BLOCKED" {
		t.Fatalf("code=%s", body.Error.Code)
	}
	if body.Error.Details["reason"] != "active_certificate" || body.Error.Details["cert_state"] != "valid" {
		t.Fatalf("details=%v", body.Error.Details)
	}
}

func TestWriteActiveOperationConflictIncludesTaskDetails(t *testing.T) {
	op := store.ActiveDeviceOperation{ID: uuid.New(), Type: "certificate_renew", State: "running"}
	rec := httptest.NewRecorder()
	writeActiveOperationConflict(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/devices/"+uuid.NewString(), nil), op, false)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d, want 409", rec.Code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "DEVICE_OPERATION_IN_PROGRESS" {
		t.Fatalf("code=%s", body.Error.Code)
	}
	if body.Error.Details["operation_id"] == nil || body.Error.Details["operation_type"] != "certificate_renew" || body.Error.Details["operation_state"] != "running" {
		t.Fatalf("details=%v", body.Error.Details)
	}
}

func TestWriteActiveOperationConflictFromError(t *testing.T) {
	op := store.ActiveDeviceOperation{ID: uuid.New(), Type: "device_delete", State: "running"}
	rec := httptest.NewRecorder()
	if !writeActiveOperationConflictFromError(rec, httptest.NewRequest(http.MethodPost, "/api/v1/device-requests/"+uuid.NewString()+"/approve", nil), activeOperationConflict(op)) {
		t.Fatal("expected typed conflict to be recognized")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d, want 409", rec.Code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != deviceDeleteInProgressCode {
		t.Fatalf("code=%s", body.Error.Code)
	}
	if body.Error.Details["operation_type"] != "device_delete" {
		t.Fatalf("details=%v", body.Error.Details)
	}
}
