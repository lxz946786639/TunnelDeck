package operations

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestValidateIssueInput(t *testing.T) {
	valid := IssueInput{CommonName: "td-dev-test01", Purpose: "issue"}
	if err := validateIssueInput(valid); err != nil {
		t.Fatalf("expected valid input, got %v", err)
	}
	invalid := IssueInput{CommonName: "bad/name", Purpose: "issue"}
	if err := validateIssueInput(invalid); err == nil {
		t.Fatal("expected invalid common name to fail")
	}
	unsupported := IssueInput{CommonName: "td-dev-test01", Purpose: "unknown"}
	if err := validateIssueInput(unsupported); err == nil {
		t.Fatal("expected unsupported purpose to fail")
	}
	rotation := IssueInput{CommonName: "td-dev-test01", Purpose: "rotate"}
	if err := validateIssueInput(rotation); err == nil {
		t.Fatal("expected rotation without rotation_from_cn to fail")
	}
	fromCN := "old-cn"
	rotation.Rotation = &fromCN
	if err := validateIssueInput(rotation); err != nil {
		t.Fatalf("expected rotation with old CN to pass, got %v", err)
	}
}

func TestStepIndex(t *testing.T) {
	if stepIndex(StepValidate) != 0 {
		t.Fatalf("expected validate to be step 0, got %d", stepIndex(StepValidate))
	}
	if stepIndex(StepAudit) != len(issueSteps)-1 {
		t.Fatalf("expected audit to be the last step, got %d", stepIndex(StepAudit))
	}
	if stepIndex("unknown") != len(issueSteps) {
		t.Fatalf("expected unknown step to map past the end, got %d", stepIndex("unknown"))
	}
}

func TestParseIssueResult(t *testing.T) {
	body, _ := json.Marshal(map[string]any{
		"common_name":   "td-dev-test01",
		"serial":        "4A3B2C",
		"fingerprint":   "AB:CD:EF",
		"output_digest": "deadbeef",
	})
	parsed, err := parseIssueResult(json.RawMessage(body))
	if err != nil {
		t.Fatalf("expected parse to succeed, got %v", err)
	}
	if parsed.Serial != "4A3B2C" {
		t.Fatalf("expected serial 4A3B2C, got %s", parsed.Serial)
	}
	missing, _ := json.Marshal(map[string]any{"common_name": "td-dev-test01"})
	if _, err := parseIssueResult(json.RawMessage(missing)); err == nil {
		t.Fatal("expected missing serial to fail")
	}
}

func TestIssueTargetStandalone(t *testing.T) {
	target := IssueTarget{New: true}
	if target.UserID != nil {
		t.Fatal("expected standalone target to have no user")
	}
	deviceID := uuid.New()
	target.ID = &deviceID
	if target.ID == nil {
		t.Fatal("expected existing device target to keep ID")
	}
}

func TestErrConfigNotReady(t *testing.T) {
	if ErrConfigNotReady == nil {
		t.Fatal("expected ErrConfigNotReady to be defined")
	}
}

func TestCertificateIssuerImplementsExecutor(t *testing.T) {
	var _ Executor = (*CertificateIssuer)(nil)
}
