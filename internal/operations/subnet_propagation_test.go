package operations

import "testing"

func TestCCDRouteLineToCIDR(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{`push "route 172.16.30.0 255.255.255.0"`, "172.16.30.0/24", true},
		{`push "route 10.20.0.0 255.255.0.0"`, "10.20.0.0/16", true},
		{`push "route 192.168.1.0 255.255.255.255"`, "192.168.1.0/32", true},
		{`push "route not-an-ip 255.255.255.0"`, "", false},
		{`push "route 172.16.30.0"`, "", false},
		{`push "route 172.16.30.0 255.0.255.0"`, "", false},
	}
	for _, tc := range cases {
		got, ok := ccdRouteLineToCIDR(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ccdRouteLineToCIDR(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCCDDNSLineToAddr(t *testing.T) {
	got, ok := ccdDNSLineToAddr(`push "dhcp-option DNS 94.140.14.14"`)
	if !ok || got != "94.140.14.14" {
		t.Fatalf("got %q, %v; want 94.140.14.14, true", got, ok)
	}
	if _, ok := ccdDNSLineToAddr(`push "dhcp-option DNS not-an-ip"`); ok {
		t.Fatal("expected invalid DNS address to be rejected")
	}
}
