package profile

import (
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	opts := Options{
		CertificateName:  "dev-1",
		CommonName:       "dev-1",
		RemoteHost:       "vpn.example.com",
		RemotePort:       11194,
		Protocol:         "tcp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		TLSCryptSuffix:   "-----BEGIN OpenVPN Static key V1-----\nYQ==\n-----END OpenVPN Static key V1-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nYQ==\n-----END PRIVATE KEY-----",
		Cipher:           "AES-256-GCM",
		RouteCIDRs:       []string{"192.168.1.0/24"},
		DNSServers:       []string{"1.1.1.1"},
		Topology:         "subnet",
	}
	out, err := Build(opts)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	// The profile must never embed usernames, passwords or TOTP secrets.
	for _, forbidden := range []string{"username", "password", "totp"} {
		if strings.Contains(strings.ToLower(s), forbidden) {
			t.Errorf("profile must not contain %q", forbidden)
		}
	}
	for _, want := range []string{"client\n", "auth-user-pass\n", "remote vpn.example.com 11194\n", "proto tcp\n", "cipher AES-256-GCM\n", "<ca>\n", "<tls-crypt>\n", "<cert>\n", "<key>\n", "route 192.168.1.0 255.255.255.0\n", "dhcp-option DNS 1.1.1.1\n", "topology subnet\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	// tls-crypt does not use key-direction; a stale tls-auth block would break
	// handshakes against the tls-crypt server.
	for _, unwanted := range []string{"key-direction", "<tls-auth>"} {
		if strings.Contains(s, unwanted) {
			t.Errorf("profile must not contain %q", unwanted)
		}
	}
}

func TestBuildFullTunnelAddsDefaultGateway(t *testing.T) {
	opts := Options{
		CertificateName:  "dev-full",
		CommonName:       "dev-full",
		RemoteHost:       "vpn.example.com",
		RemotePort:       11194,
		Protocol:         "tcp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nYQ==\n-----END PRIVATE KEY-----",
		Cipher:           "AES-256-GCM",
		FullTunnel:       true,
		DNSServers:       []string{"1.1.1.1", "8.8.8.8"},
		Topology:         "subnet",
	}
	out, err := Build(opts)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "redirect-gateway def1\n") {
		t.Error("full tunnel profile is missing redirect-gateway def1")
	}
	if strings.Contains(s, "\nroute ") {
		t.Error("full tunnel profile must not contain split-tunnel route directives")
	}
	if !strings.Contains(s, "dhcp-option DNS 1.1.1.1\n") || !strings.Contains(s, "dhcp-option DNS 8.8.8.8\n") {
		t.Error("full tunnel profile is missing client DNS directives")
	}
	if strings.Contains(s, "push \"dhcp-option DNS") {
		t.Error("client profile must not contain server-only push DNS directives")
	}
}

func TestBuildSplitTunnelDoesNotAddDefaultGateway(t *testing.T) {
	opts := Options{
		CertificateName:  "dev-split",
		CommonName:       "dev-split",
		RemoteHost:       "vpn.example.com",
		RemotePort:       11194,
		Protocol:         "tcp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nYQ==\n-----END PRIVATE KEY-----",
		Cipher:           "AES-256-GCM",
		RouteCIDRs:       []string{"172.16.0.0/12"},
		FullTunnel:       false,
	}
	out, err := Build(opts)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Contains(s, "redirect-gateway") {
		t.Error("split tunnel profile must not redirect the default gateway")
	}
	if !strings.Contains(s, "route 172.16.0.0 255.240.0.0\n") {
		t.Error("split tunnel profile is missing its route")
	}
}

func TestBuildRejectsBadInput(t *testing.T) {
	base := Options{
		CertificateName:  "dev-1",
		RemoteHost:       "vpn.example.com",
		RemotePort:       1194,
		Protocol:         "tcp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nYQ==\n-----END PRIVATE KEY-----",
		Cipher:           "AES-256-GCM",
	}
	base.Cipher = ""
	if _, err := Build(base); err == nil {
		t.Error("expected error for missing cipher")
	}
	bad := base
	bad.RemotePort = 0
	if _, err := Build(bad); err == nil {
		t.Error("expected error for bad port")
	}
	bad = base
	bad.Protocol = "sctp"
	if _, err := Build(bad); err == nil {
		t.Error("expected error for bad protocol")
	}
	bad = base
	bad.RouteCIDRs = []string{"192.168.1.0/33"}
	if _, err := Build(bad); err == nil {
		t.Error("expected error for bad CIDR")
	}
	bad = base
	bad.DNSServers = []string{"999.1.1.1"}
	if _, err := Build(bad); err == nil {
		t.Error("expected error for bad DNS")
	}
	bad = base
	bad.Cipher = "lower case"
	if _, err := Build(bad); err == nil {
		t.Error("expected error for bad cipher")
	}
	bad = base
	bad.Cipher = "AES-256-GCM"
	bad.TLSCryptSuffix = "-----BEGIN OpenVPN Static key V1-----\nnot-base64\n-----END OpenVPN Static key V1-----"
	if _, err := Build(bad); err == nil {
		t.Error("expected error for invalid TLS crypt key")
	}
	bad.Topology = "invalid"
	if _, err := Build(bad); err == nil {
		t.Error("expected error for invalid topology")
	}
	for _, topology := range []string{"net30", "p2p"} {
		bad.Topology = topology
		if _, err := Build(bad); err == nil {
			t.Errorf("expected %s topology to be rejected", topology)
		}
	}

}

func TestNormalizeRemoteHostAndIPv6Rendering(t *testing.T) {
	cases := map[string]string{
		" VPN.Example.COM. ": "vpn.example.com",
		"203.0.113.10":       "203.0.113.10",
		"[2001:db8::1]":      "2001:db8::1",
		"2001:0db8::0001":    "2001:db8::1",
	}
	for input, want := range cases {
		got, err := NormalizeRemoteHost(input)
		if err != nil || got != want {
			t.Fatalf("NormalizeRemoteHost(%q) = %q, %v; want %q", input, got, err, want)
		}
	}
	for _, input := range []string{"1.2.3.999", "bad_host.example", "-bad.example", "bad-.example", "fe80::1%eth0"} {
		if _, err := NormalizeRemoteHost(input); err == nil {
			t.Fatalf("expected %q to be rejected", input)
		}
	}
	opts := Options{
		CertificateName:  "dev-v6",
		RemoteHost:       "2001:db8::1",
		RemotePort:       1194,
		Protocol:         "udp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nYQ==\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nYQ==\n-----END PRIVATE KEY-----",
		Cipher:           "AES-256-GCM",
	}
	out, err := Build(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "remote [2001:db8::1] 1194\n") {
		t.Fatalf("IPv6 remote was not bracketed: %s", out)
	}
}
