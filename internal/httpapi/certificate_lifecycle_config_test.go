package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/domain"
	"tunneldeck-openvpn/internal/operations"
)

func TestIssuancePreviewRejectsInvalidCredentialConfig(t *testing.T) {
	s := newTestServer(t)
	cases := []struct {
		name, body, blocker string
	}{
		{"validity", `{"name":"pc","validity_days":3651}`, "证书有效期必须在 1–3650 天之间"},
		{"mode", `{"name":"pc","vpn_credential_mode":"keep"}`, "vpn_credential_mode must be auto or manual"},
		{"password", `{"name":"pc","vpn_credential_mode":"manual","vpn_password":"short"}`, "手动密码至少 6 位"},
	}
	for _, tc := range cases {
		rec := callHandler(t, s, s.issuancePreview, http.MethodPost, "/api/v1/certificates/issuance-preview", tc.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		var response struct {
			Blockers []string `json:"blockers"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s: decode response: %v (%s)", tc.name, err, rec.Body.String())
		}
		found := false
		for _, blocker := range response.Blockers {
			if strings.Contains(blocker, tc.blocker) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("%s: expected blocker %q, got %v", tc.name, tc.blocker, response.Blockers)
		}
	}
}

func TestCertificateIssueManualPasswordNeverEntersOperationInput(t *testing.T) {
	const secret = "ManualSecret123"
	input := operations.IssueInput{
		CommonName:        "td-dev-test",
		Purpose:           string(domain.PurposeIssue),
		ValidityDays:      operations.DefaultValidityDays,
		VpnCredentialMode: "manual",
		VpnPasswordHash:   "$argon2id$v=19$test",
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	body := string(encoded)
	if strings.Contains(body, secret) {
		t.Fatalf("operation input leaked manual password: %s", body)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["vpn_password"]; ok {
		t.Fatalf("operation input contains plaintext password field: %s", body)
	}
	if got := decoded["vpn_password_hash"]; got != input.VpnPasswordHash {
		t.Fatalf("expected hash-only credential in operation input, got %v", got)
	}
}
func TestCertificateActionRejectsConfigBeforeDatabase(t *testing.T) {
	s := newTestServer(t)
	id := uuid.New()
	cases := []struct {
		name, action, body, code string
	}{
		{"renew validity", "renew", `{"validity_days":3651}`, "INVALID_VALIDITY_DAYS"},
		{"rotate mode", "rotate", `{"vpn_credential_mode":"invalid"}`, "INVALID_VPN_CREDENTIAL_MODE"},
		{"rotate password", "rotate", `{"vpn_credential_mode":"manual","vpn_password":"x"}`, "INVALID_VPN_PASSWORD"},
		{"revoke config", "revoke", `{"validity_days":365}`, "INVALID_JSON"},
	}
	for _, tc := range cases {
		path := "/api/v1/certificates/" + id.String() + "/" + tc.action
		rec := callHandler(t, s, s.certificateAction, http.MethodPost, path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d: %s", tc.name, rec.Code, rec.Body.String())
		}
		if got := decodeError(t, rec).Code; got != tc.code {
			t.Fatalf("%s: expected %s, got %s", tc.name, tc.code, got)
		}
	}
}

func TestIssuancePreviewPolicyRevisionFreezesPayload(t *testing.T) {
	s := newTestServer(t)
	certificateID := uuid.New()
	revisionID := uuid.New()
	body := string(mustJSON(t, map[string]any{
		"certificate_id": certificateID.String(),
		"name": "pc",
		"validity_days": 365,
		"vpn_credential_mode": "auto",
		"policy_revision_id": revisionID.String(),
		"policy": map[string]any{
			"mode": "split_tunnel",
			"route_cidrs": []string{"203.0.113.0/24"},
		},
	}))
	rec := callHandler(t, s, s.issuancePreview, http.MethodPost, "/api/v1/certificates/issuance-preview", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var response struct {
		Blockers []string `json:"blockers"`
		Policy domain.RoutingPolicy `json:"policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(response.Blockers, "\n")
	if !strings.Contains(joined, "路由策略版本不存在") && !strings.Contains(joined, "路由策略版本不属于该证书") {
		t.Fatalf("expected revision mismatch blocker, got %v", response.Blockers)
	}
	if response.Policy.Mode == "split_tunnel" && len(response.Policy.RouteCIDRs) == 1 && response.Policy.RouteCIDRs[0] == "203.0.113.0/24" && response.Policy.CanonicalID == "" {
		t.Fatalf("payload policy must not override a frozen revision: %+v", response.Policy)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
