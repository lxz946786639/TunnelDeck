package profile

import (
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	opts := Options{
		DeviceName:       "dev-1",
		CommonName:       "dev-1",
		RemoteHost:       "vpn.example.com",
		RemotePort:       11194,
		Protocol:         "tcp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----",
		TLSCryptSuffix:   "-----BEGIN OpenVPN Static key V1-----\nxyz\n-----END OpenVPN Static key V1-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nccc\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nk\n-----END PRIVATE KEY-----",
		Cipher:           "AES-128-CBC",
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
	for _, want := range []string{"client\n", "auth-user-pass\n", "remote vpn.example.com 11194\n", "proto tcp\n", "cipher AES-128-CBC\n", "<ca>\n", "<tls-auth>\n", "<cert>\n", "<key>\n", "route 192.168.1.0/24\n", "push \"dhcp-option DNS 1.1.1.1\"\n", "topology subnet\n", "key-direction 1\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestBuildRejectsBadInput(t *testing.T) {
	base := Options{
		DeviceName:       "dev-1",
		RemoteHost:       "vpn.example.com",
		RemotePort:       1194,
		Protocol:         "tcp",
		CASuffix:         "-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----",
		ClientCertSuffix: "-----BEGIN CERTIFICATE-----\nccc\n-----END CERTIFICATE-----",
		ClientKeySuffix:  "-----BEGIN PRIVATE KEY-----\nk\n-----END PRIVATE KEY-----",
		Cipher:           "AES-128-CBC",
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
}
