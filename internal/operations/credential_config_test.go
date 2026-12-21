package operations

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeValidityDays(t *testing.T) {
	tests := []struct {
		in   int
		want int
		fail bool
	}{
		{in: 0, want: 365},
		{in: 1, want: 1},
		{in: 3650, want: 3650},
		{in: -1, fail: true},
		{in: 3651, fail: true},
	}
	for _, tc := range tests {
		got, err := NormalizeValidityDays(tc.in)
		if tc.fail {
			if err == nil {
				t.Fatalf("expected %d to fail", tc.in)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeValidityDays(%d) = %d, %v; want %d", tc.in, got, err, tc.want)
		}
	}
}

func TestNormalizeCredentialModes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"", "auto"}, {"auto", "auto"}, {"manual", "manual"}} {
		got, err := NormalizeIssueCredentialMode(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("issue mode %q = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeIssueCredentialMode("keep"); err == nil {
		t.Fatal("issue mode keep must fail")
	}
	for _, tc := range []struct{ in, want string }{{"", "keep"}, {"keep", "keep"}, {"auto", "auto"}, {"manual", "manual"}} {
		got, err := NormalizeLifecycleCredentialMode(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("lifecycle mode %q = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	if _, err := NormalizeLifecycleCredentialMode("bogus"); err == nil {
		t.Fatal("invalid lifecycle mode must fail")
	}
}

func TestValidateManualVpnPassword(t *testing.T) {
	if err := ValidateManualVpnPassword("12345", 6); err == nil {
		t.Fatal("password shorter than 6 must fail")
	}
	if err := ValidateManualVpnPassword("123456", 6); err != nil {
		t.Fatalf("six-character password must pass: %v", err)
	}
	// Floor protection: a configured minimum below 6 is clamped to 6.
	if err := ValidateManualVpnPassword("12345", 3); err == nil {
		t.Fatal("floor clamp must reject 5-character password")
	}
	if err := ValidateManualVpnPassword("1234567", 8); err == nil {
		t.Fatal("password shorter than configured minimum must fail")
	}
	if err := ValidateManualVpnPassword("12345678", 8); err != nil {
		t.Fatalf("eight-character password must pass for minimum 8: %v", err)
	}
	if err := ValidateManualVpnPasswordHash(""); err == nil {
		t.Fatal("empty hash must fail")
	}
	if err := ValidateManualVpnPasswordHash("plaintext-password"); err == nil {
		t.Fatal("plain password must not pass as hash")
	}
	if err := ValidateManualVpnPasswordHash("$argon2id$v=19$test"); err != nil {
		t.Fatalf("argon2id hash must pass: %v", err)
	}
}

func TestNormalizeIssueInputCredentialFields(t *testing.T) {
	in, err := NormalizeIssueInput(IssueInput{CommonName: "td-dev-test01", Purpose: "issue", VpnCredentialMode: "manual", VpnPasswordHash: "plain"})
	if err == nil {
		t.Fatal("manual input without hash must fail")
	}
	in.VpnPasswordHash = "$argon2id$v=19$test"
	in, err = NormalizeIssueInput(in)
	if err != nil || in.ValidityDays != 365 || in.VpnCredentialMode != "manual" {
		t.Fatalf("unexpected normalized input: %+v, %v", in, err)
	}
	encoded, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "plain") {
		t.Fatalf("operation input leaked plaintext: %s", encoded)
	}
}
