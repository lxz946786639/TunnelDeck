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

func TestWriteCertificateAssetDeleteBlockedIncludesCertificateDetails(t *testing.T) {
	notAfter := time.Now().UTC().Add(time.Hour)
	rec := httptest.NewRecorder()
	writeCertificateAssetDeleteBlocked(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/certificates/"+uuid.NewString(), nil), domain.CertificateAssetDeleteEligibility{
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
	if body.Error.Code != "CERTIFICATE_DELETE_BLOCKED" {
		t.Fatalf("code=%s", body.Error.Code)
	}
	if body.Error.Details["reason"] != "active_certificate" || body.Error.Details["cert_state"] != "valid" {
		t.Fatalf("details=%v", body.Error.Details)
	}
}

func TestWriteActiveOperationConflictIncludesTaskDetails(t *testing.T) {
	op := store.ActiveCertificateAssetOperation{ID: uuid.New(), Type: "certificate_renew", State: "running"}
	rec := httptest.NewRecorder()
	writeActiveOperationConflict(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/certificates/"+uuid.NewString(), nil), op, false)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d, want 409", rec.Code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "CERTIFICATE_OPERATION_IN_PROGRESS" {
		t.Fatalf("code=%s", body.Error.Code)
	}
	if body.Error.Details["operation_id"] == nil || body.Error.Details["operation_type"] != "certificate_renew" || body.Error.Details["operation_state"] != "running" {
		t.Fatalf("details=%v", body.Error.Details)
	}
}

func TestWriteActiveOperationConflictFromError(t *testing.T) {
	op := store.ActiveCertificateAssetOperation{ID: uuid.New(), Type: "certificate_delete", State: "running"}
	rec := httptest.NewRecorder()
	if !writeActiveOperationConflictFromError(rec, httptest.NewRequest(http.MethodPost, "/api/v1/certificate-requests/"+uuid.NewString()+"/approve", nil), activeOperationConflict(op)) {
		t.Fatal("expected typed conflict to be recognized")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d, want 409", rec.Code)
	}
	var body errorEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != certificateDeleteInProgressCode {
		t.Fatalf("code=%s", body.Error.Code)
	}
	if body.Error.Details["operation_type"] != "certificate_delete" {
		t.Fatalf("details=%v", body.Error.Details)
	}
}
