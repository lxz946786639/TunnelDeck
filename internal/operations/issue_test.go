package operations

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/domain"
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

func TestValidateAgentIssueResult(t *testing.T) {
	valid := agentIssueResult{CommonName: "td-dev-test01", Serial: "4A3B2C"}
	if err := validateAgentIssueResult(valid, "td-dev-test01"); err != nil {
		t.Fatalf("expected matching common name to pass, got %v", err)
	}
	for _, result := range []agentIssueResult{{Serial: "4A3B2C"}, {CommonName: "td-dev-other", Serial: "4A3B2C"}} {
		if err := validateAgentIssueResult(result, "td-dev-test01"); err == nil {
			t.Fatalf("expected mismatched agent result to fail: %+v", result)
		}
	}
}

func TestIssueTargetStandalone(t *testing.T) {
	target := IssueTarget{New: true}
	if target.UserID != nil {
		t.Fatal("expected standalone target to have no user")
	}
	certificateID := uuid.New()
	target.ID = &certificateID
	if target.ID == nil {
		t.Fatal("expected existing certificate target to keep ID")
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

func TestPrepareVpnCredentialAuto(t *testing.T) {
	issuer := &CertificateIssuer{Auth: &auth.Service{Config: config.Config{VpnCredentialSecret: "test-credential-secret"}}}
	state := issueState{issuer: issuer, in: IssueInput{CommonName: "td-dev-test01", VpnCredentialMode: "auto"}}
	if err := state.prepareVpnCredential(); err != nil {
		t.Fatalf("prepare auto credential failed: %v", err)
	}
	if state.vpnPasswordSource != "auto" || state.vpnPasswordHash == "" || state.vpnPasswordEncrypted == "" {
		t.Fatalf("prepared credential is incomplete: %+v", state)
	}
	if strings.Contains(state.vpnPasswordEncrypted, "Tun-") {
		t.Fatal("encrypted password contains plaintext marker")
	}
	if !strings.HasPrefix(state.vpnPasswordHash, "$argon2id$") {
		t.Fatalf("unexpected password hash: %s", state.vpnPasswordHash)
	}
}

func TestPrepareVpnCredentialWithoutSecret(t *testing.T) {
	issuer := &CertificateIssuer{Auth: &auth.Service{}}
	state := issueState{issuer: issuer, in: IssueInput{CommonName: "td-dev-test01", VpnCredentialMode: "auto"}}
	if err := state.prepareVpnCredential(); err == nil {
		t.Fatal("missing credential secret must fail before certificate issuance")
	}
}

func TestValidateTempCertificateCommonNameRule(t *testing.T) {
	valid := IssueInput{
		CertificateType:   "temp",
		CommonName:        "zhangsan-temp-Ab12Cd",
		Purpose:           "issue",
		VpnCredentialMode: "auto",
		Policy:            domain.RoutingPolicy{Mode: domain.PolicySplitTunnel, RouteCIDRs: []string{"10.8.0.0/24"}},
		ValidityHours:     6,
	}
	if err := validateIssueInput(valid); err != nil {
		t.Fatalf("new temporary common name rejected: %v", err)
	}
	legacy := valid
	legacy.CommonName = "zhangsan-Ab12Cd"
	if err := validateIssueInput(legacy); err == nil {
		t.Fatal("legacy temporary common name without -temp- must be rejected")
	}
}
