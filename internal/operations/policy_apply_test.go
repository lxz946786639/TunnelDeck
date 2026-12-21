package operations

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
	"ovpn-admin/internal/domain"
)

type policyApplyStoreStub struct {
	revision domain.PolicyRevision
	device   domain.Device
	active   uuid.UUID
	applied  uuid.UUID
}

func (s *policyApplyStoreStub) FindPolicyRevisionByID(context.Context, uuid.UUID) (domain.PolicyRevision, error) {
	return s.revision, nil
}

func (s *policyApplyStoreStub) FindDevice(context.Context, uuid.UUID) (domain.Device, error) {
	return s.device, nil
}

func (s *policyApplyStoreStub) SetDeviceActivePolicy(_ context.Context, _, revisionID uuid.UUID) error {
	s.active = revisionID
	return nil
}

func (s *policyApplyStoreStub) MarkPolicyRevisionApplied(_ context.Context, revisionID uuid.UUID) error {
	s.applied = revisionID
	return nil
}

func TestPolicyApplyUnissuedDeviceDefersUntilIssuance(t *testing.T) {
	deviceID, revisionID := uuid.New(), uuid.New()
	st := &policyApplyStoreStub{
		revision: domain.PolicyRevision{ID: revisionID, DeviceID: deviceID, Mode: domain.PolicySplitTunnel},
		device:   domain.Device{ID: deviceID},
	}
	ccdCalls := 0
	executor := &PolicyApplyExecutor{
		WriteCCD: func(context.Context, string, map[string]any) (any, error) {
			ccdCalls++
			return nil, nil
		},
	}
	executor.Store = st
	input, _ := json.Marshal(PolicyApplyInput{DeviceID: deviceID, PolicyRevisionID: revisionID})
	result, err := executor.Execute(context.Background(), domain.Operation{RequestID: "req-1"}, input)
	if err != nil {
		t.Fatalf("unissued policy apply must succeed: %v", err)
	}
	if ccdCalls != 0 {
		t.Fatalf("unissued device must not write CCD, got %d calls", ccdCalls)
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

func TestPolicyApplyIssuedDeviceMarksApplied(t *testing.T) {
	deviceID, revisionID := uuid.New(), uuid.New()
	st := &policyApplyStoreStub{
		revision: domain.PolicyRevision{ID: revisionID, DeviceID: deviceID, Mode: domain.PolicySplitTunnel},
		device:   domain.Device{ID: deviceID, CurrentCN: "td-dev-test01"},
	}
	ccdCalls := 0
	executor := &PolicyApplyExecutor{
		WriteCCD: func(context.Context, string, map[string]any) (any, error) {
			ccdCalls++
			return nil, nil
		},
	}
	executor.Store = st
	input, _ := json.Marshal(PolicyApplyInput{DeviceID: deviceID, PolicyRevisionID: revisionID})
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
	deviceID, revisionID := uuid.New(), uuid.New()
	st := &policyApplyStoreStub{
		revision: domain.PolicyRevision{ID: revisionID, DeviceID: deviceID, Mode: domain.PolicySplitTunnel},
		device:   domain.Device{ID: deviceID, CurrentCN: "td-dev-test01"},
	}
	executor := &PolicyApplyExecutor{
		WriteCCD: func(context.Context, string, map[string]any) (any, error) {
			return nil, errors.New("boom")
		},
	}
	executor.Store = st
	input, _ := json.Marshal(PolicyApplyInput{DeviceID: deviceID, PolicyRevisionID: revisionID})
	if _, err := executor.Execute(context.Background(), domain.Operation{RequestID: "req-1"}, input); err == nil {
		t.Fatal("CCD write failure must fail the operation")
	}
	if st.applied != uuid.Nil {
		t.Fatal("failed CCD write must not mark revision applied")
	}
}
