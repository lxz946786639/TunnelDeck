package store

import (
	"regexp"
	"strings"
	"testing"

	"tunneldeck-openvpn/internal/domain"
)

func TestRandomTempCNSuffixFormat(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 200; i++ {
		suffix, err := randomTempCNSuffix()
		if err != nil {
			t.Fatalf("random suffix failed: %v", err)
		}
		if len(suffix) != 6 || !regexp.MustCompile(`^[A-Za-z0-9]{6}$`).MatchString(suffix) {
			t.Fatalf("invalid suffix %q", suffix)
		}
		seen[suffix] = true
	}
	if len(seen) < 190 {
		t.Fatalf("random suffix distribution looks too narrow: %d unique", len(seen))
	}
}

func TestNormalizeTempCNBase(t *testing.T) {
	cases := []struct{ input, want string }{
		{"zhangsan", "zhangsan"},
		{"  Zhang.San_01  ", "Zhang.San_01"},
		{"中文用户", ""},
		{"-_.alice-_.", "alice"},
	}
	for _, tc := range cases {
		if got := normalizeTempCNBase(tc.input); got != tc.want {
			t.Errorf("normalizeTempCNBase(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	if got := normalizeTempCNBase(strings.Repeat("a", 120)); len(got) != 100 {
		t.Fatalf("base should be capped at 100 bytes, got %d", len(got))
	}
}

func TestTempCertificateCommonNameFormat(t *testing.T) {
	cn := domain.TempCertificateCommonName("zhangsan", "Ab12Cd")
	if cn != "zhangsan-temp-Ab12Cd" {
		t.Fatalf("temp common name = %q, want zhangsan-temp-Ab12Cd", cn)
	}
	if !domain.IsTempCertificateCommonName(cn) {
		t.Fatalf("generated name %q must satisfy the temp naming rule", cn)
	}
	if domain.IsTempCertificateCommonName("zhangsan-Ab12Cd") {
		t.Fatal("legacy temp name without -temp- must not satisfy the new rule")
	}
	if domain.IsTempCertificateCommonName("zhangsan-temp-Ab12C") {
		t.Fatal("temp name with a five-character suffix must be rejected")
	}
}
