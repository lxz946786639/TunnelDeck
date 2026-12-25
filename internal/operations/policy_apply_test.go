package operations

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/domain"
)

type policyApplyStoreStub struct {
	revision domain.PolicyRevision
	certificate   domain.CertificateAsset
	active   uuid.UUID
	applied  uuid.UUID
}

func (s *policyApplyStoreStub) FindPolicyRevisionByID(context.Context, uuid.UUID) (domain.PolicyRevision, error) {
	return s.revision, nil
}

func (s *policyApplyStoreStub) FindCertificateAsset(context.Context, uuid.UUID) (domain.CertificateAsset, error) {
	return s.certificate, nil
}

func (s *policyApplyStoreStub) SetCertificateAssetActivePolicy(_ context.Context, _, revisionID uuid.UUID) error {
	s.active = revisionID
	return nil
}

func (s *policyApplyStoreStub) MarkPolicyRevisionApplied(_ context.Context, revisionID uuid.UUID) error {
	s.applied = revisionID
	return nil
}

func TestPolicyApplyUnissuedCertificateAssetDefersUntilIssuance(t *testing.T) {
	certificateID, revisionID := uuid.New(), uuid.New()
	st := &policyApplyStoreStub{
		revision: domain.PolicyRevision{ID: revisionID, CertificateID: certificateID, Mode: domain.PolicySplitTunnel},
		certificate:   domain.CertificateAsset{ID: certificateID},
	}
	ccdCalls := 0
	executor := &PolicyApplyExecutor{
		WriteCCD: func(context.Context, string, map[string]any) (any, error) {
			ccdCalls++
			return nil, nil
		},
	}
	executor.Store = st
	input, _ := json.Marshal(PolicyApplyInput{CertificateID: certificateID, PolicyRevisionID: revisionID})
	result, err := executor.Execute(context.Background(), domain.Operation{RequestID: "req-1"}, input)
	if err != nil {
		t.Fatalf("unissued policy apply must succeed: %v", err)
	}
	if ccdCalls != 0 {
		t.Fatalf("unissued certificate must not write CCD, got %d calls", ccdCalls)
	}
	if st.active != revisionID {
		t.Fatalf("active policy was not set: %s", st.active)
	}
	if st.applied != uuid.Nil {
		t.Fatal("revision must remain pending until issuance")
	}
	body, _ := json.Marshal(result)
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["deferred_until_issuance"] != true || payload["applied"] != false {
		t.Fatalf("unexpected deferred result: %s", body)
	}
}

func TestPolicyApplyIssuedCertificateAssetMarksApplied(t *testing.T) {
	certificateID, revisionID := uuid.New(), uuid.New()
	st := &policyApplyStoreStub{
		revision: domain.PolicyRevision{ID: revisionID, CertificateID: certificateID, Mode: domain.PolicySplitTunnel},
		certificate:   domain.CertificateAsset{ID: certificateID, CurrentCN: "td-dev-test01"},
	}
	ccdCalls := 0
	executor := &PolicyApplyExecutor{
		WriteCCD: func(context.Context, string, map[string]any) (any, error) {
			ccdCalls++
			return nil, nil
		},
	}
	executor.Store = st
	input, _ := json.Marshal(PolicyApplyInput{CertificateID: certificateID, PolicyRevisionID: revisionID})
	if _, err := executor.Execute(context.Background(), domain.Operation{RequestID: "req-1"}, input); err != nil {
		t.Fatalf("issued policy apply failed: %v", err)
	}
	if ccdCalls != 1 {
		t.Fatalf("expected one CCD write, got %d", ccdCalls)
	}
	if st.active != revisionID || st.applied != revisionID {
		t.Fatalf("policy was not activated and applied: active=%s applied=%s", st.active, st.applied)
	}
}

func TestPolicyApplyCCDWriteFailure(t *testing.T) {
	certificateID, revisionID := uuid.New(), uuid.New()
	st := &policyApplyStoreStub{
		revision: domain.PolicyRevision{ID: revisionID, CertificateID: certificateID, Mode: domain.PolicySplitTunnel},
		certificate:   domain.CertificateAsset{ID: certificateID, CurrentCN: "td-dev-test01"},
	}
	executor := &PolicyApplyExecutor{
		WriteCCD: func(context.Context, string, map[string]any) (any, error) {
			return nil, errors.New("boom")
		},
	}
	executor.Store = st
	input, _ := json.Marshal(PolicyApplyInput{CertificateID: certificateID, PolicyRevisionID: revisionID})
	if _, err := executor.Execute(context.Background(), domain.Operation{RequestID: "req-1"}, input); err == nil {
		t.Fatal("CCD write failure must fail the operation")
	}
	if st.applied != uuid.Nil {
		t.Fatal("failed CCD write must not mark revision applied")
	}
}
