package domain

import (
	"net/netip"
	"strings"
	"testing"
)

func TestRoutingPolicyNormalizeCanonicalizesAndRejectsUnsafeRoutes(t *testing.T) {
	allowedRoutes := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}
	allowedDNS := []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")}
	vpn := netip.MustParsePrefix("10.8.0.0/24")

	policy, err := (RoutingPolicy{Mode: PolicySplitTunnel, RouteCIDRs: []string{"10.20.2.4/24", "10.20.1.0/24"}, DNSServers: []string{"10.20.0.53"}}).Normalize(allowedRoutes, allowedDNS, vpn)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(policy.RouteCIDRs, ","); got != "10.20.1.0/24,10.20.2.0/24" {
		t.Fatalf("unexpected normalized routes: %s", got)
	}
	if policy.CanonicalID == "" {
		t.Fatal("canonical digest is empty")
	}

	for name, candidate := range map[string]RoutingPolicy{
		"default route in split mode": {Mode: PolicySplitTunnel, RouteCIDRs: []string{"0.0.0.0/0"}},
		"vpn overlap":                 {Mode: PolicySplitTunnel, RouteCIDRs: []string{"10.8.0.0/25"}},
		"route overlap":               {Mode: PolicySplitTunnel, RouteCIDRs: []string{"10.20.0.0/17", "10.20.64.0/18"}},
		"unapproved DNS":              {Mode: PolicySplitTunnel, DNSServers: []string{"1.1.1.1"}},
	} {
		if _, err := candidate.Normalize(allowedRoutes, allowedDNS, vpn); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestRoutingPolicyNormalizeEmptyAllowlistIsUnrestricted(t *testing.T) {
	vpn := netip.MustParsePrefix("10.8.0.0/24")
	policy, err := (RoutingPolicy{
		Mode:        PolicySplitTunnel,
		RouteCIDRs:  []string{"192.168.50.0/24"},
		DNSServers:  []string{"114.114.114.114", "8.8.8.8"},
		Inherited:   true,
		Source:      "admin_custom",
	}).Normalize(nil, nil, vpn)
	if err != nil {
		t.Fatalf("empty allowlists should be unrestricted: %v", err)
	}
	if len(policy.DNSServers) != 2 {
		t.Fatalf("unexpected dns result: %#v", policy.DNSServers)
	}
	policy, err = (RoutingPolicy{Mode: PolicySplitTunnel, RouteCIDRs: []string{"192.168.50.0/24"}}).
		Normalize([]netip.Prefix{}, []netip.Prefix{}, vpn)
	if err != nil {
		t.Fatalf("empty (non-nil) allowlists should be unrestricted: %v", err)
	}
}

func TestFullTunnelClearsSplitRoutes(t *testing.T) {
	policy, err := (RoutingPolicy{Mode: PolicyFullTunnel, RouteCIDRs: []string{"10.20.0.0/16"}}).Normalize(nil, nil, netip.MustParsePrefix("10.8.0.0/24"))
	if err == nil || !strings.Contains(err.Error(), "cannot include split routes") {
		t.Fatalf("expected full tunnel route validation error, got %v", err)
	}
	policy, err = (RoutingPolicy{Mode: PolicyFullTunnel}).Normalize(nil, nil, netip.MustParsePrefix("10.8.0.0/24"))
	if err != nil || len(policy.RouteCIDRs) != 0 {
		t.Fatalf("unexpected full tunnel result: %#v %v", policy, err)
	}
}
