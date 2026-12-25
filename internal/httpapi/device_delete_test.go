package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/store"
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

func TestOwnedCertificateDeletableAllowsFailedIssuance(t *testing.T) {
	cases := []struct {
		name    string
		state   domain.CertificateAssetState
		revoked bool
		status  string
		want    bool
	}{
		{"pending request", domain.CertificateAssetPending, false, "pending", true},
		{"rejected request", domain.CertificateAssetRejected, false, "rejected", true},
		{"revoked certificate", domain.CertificateAssetDisabled, true, "revoked", true},
		{"failed issuance stored as disabled", domain.CertificateAssetDisabled, false, store.CertStatusFailed, true},
		{"failed issuance stored as failed", domain.CertificateAssetFailed, false, store.CertStatusFailed, true},
		{"active usable certificate", domain.CertificateAssetActive, false, "valid", false},
		{"disabled usable certificate", domain.CertificateAssetDisabled, false, "disabled", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ownedCertificateDeletable(domain.CertificateAsset{State: tc.state}, tc.revoked, tc.status)
			if got != tc.want {
				t.Fatalf("ownedCertificateDeletable = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestReusablePolicyRevision(t *testing.T) {
	for _, result := range []string{"", "pending", "applied"} {
		if !reusablePolicyRevision(result) {
			t.Fatalf("result %q must be reusable", result)
		}
	}
	for _, result := range []string{"failed", "rolled_back", "manual_recovery_required", "not_ready", "superseded"} {
		if reusablePolicyRevision(result) {
			t.Fatalf("result %q must not be reused for reissue", result)
		}
	}
}

func TestApprovalTargetBlockedAllowsRecoverableFailures(t *testing.T) {
	if approvalTargetBlocked(domain.CertificateAssetDisabled, false, false) != true {
		t.Fatal("plain disabled certificate approval must stay blocked")
	}
	if approvalTargetBlocked(domain.CertificateAssetDisabled, false, true) {
		t.Fatal("failed issuance certificate approval must be allowed")
	}
	if approvalTargetBlocked(domain.CertificateAssetDisabled, true, false) {
		t.Fatal("revoked certificate approval must be allowed")
	}
	if approvalTargetBlocked(domain.CertificateAssetFailed, false, true) {
		t.Fatal("failed asset state approval must be allowed")
	}
}

func TestCanReadOperationAllowsCertificateOwner(t *testing.T) {
	ownerID := uuid.New()
	otherID := uuid.New()
	certID := uuid.New()
	owner := auth.Session{User: domain.User{ID: ownerID, Role: domain.RoleUser}}
	admin := auth.Session{User: domain.User{ID: uuid.New(), Role: domain.RoleAdmin}}
	certOp := domain.Operation{TargetType: "certificate", TargetID: &certID}
	owns := func(userID, id uuid.UUID) bool { return userID == ownerID && id == certID }
	if !canReadOperation(certOp, owner, func(id uuid.UUID) bool { return owns(ownerID, id) }) {
		t.Fatal("certificate owner must be able to read their certificate task")
	}
	if canReadOperation(certOp, auth.Session{User: domain.User{ID: otherID, Role: domain.RoleUser}}, func(id uuid.UUID) bool { return owns(otherID, id) }) {
		t.Fatal("unrelated user must not read another user's certificate task")
	}
	if !canReadOperation(certOp, admin, nil) {
		t.Fatal("administrator must be able to read any task")
	}
	selfOp := domain.Operation{TargetType: "user", TargetID: &ownerID}
	if !canReadOperation(selfOp, owner, nil) {
		t.Fatal("user must still be able to read tasks targeting themselves")
	}
}
