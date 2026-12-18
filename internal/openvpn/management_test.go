package openvpn

import (
	"testing"
	"time"
)

func TestParseStatusLines(t *testing.T) {
	lines := []string{
		"TITLE,OpenVPN 2.7.10\r",
		// status 3 layout: CN,RealAddr,VPNIP,VPN6,Rx,Tx,Since,SinceT,User,ClientID,PeerID,Cipher
		"CLIENT_LIST,device-a,192.0.2.10:50000,10.8.0.6,1234,5678,2026-12-18 08:00:00,1797595308,UNDEF,128,0,AES-256-GCM",
		"END",
	}
	result := Snapshot{CapturedAt: time.Now().UTC()}
	for _, line := range lines {
		parseStatusLine(&result, line)
	}
	if result.Epoch != "OpenVPN 2.7.10" || len(result.Sessions) != 1 {
		t.Fatalf("unexpected snapshot: %#v", result)
	}
	if result.Sessions[0].CID != 128 || result.Sessions[0].BytesIn != 1234 || result.Sessions[0].BytesOut != 5678 {
		t.Fatalf("unexpected session: %#v", result.Sessions[0])
	}
	if result.Sessions[0].SourceIP != "192.0.2.10" || result.Sessions[0].SourcePort != 50000 {
		t.Fatalf("unexpected source: %#v", result.Sessions[0])
	}
	if result.Sessions[0].VPNAddress != "10.8.0.6" {
		t.Fatalf("unexpected vpn address: %#v", result.Sessions[0])
	}
}

func TestParseRealAddress(t *testing.T) {
	cases := []struct {
		in       string
		wantIP   string
		wantPort int
	}{
		{"tcp4-server:192.0.2.10:50144", "192.0.2.10", 50144},
		{"udp4-server:192.0.2.11:51234", "192.0.2.11", 51234},
		{"192.0.2.10:50000", "192.0.2.10", 50000},
		{"192.0.2.10", "192.0.2.10", 0},
		{"", "", 0},
	}
	for _, c := range cases {
		ip, port := parseRealAddress(c.in)
		if ip != c.wantIP || port != c.wantPort {
			t.Errorf("parseRealAddress(%q) = %q,%d; want %q,%d", c.in, ip, port, c.wantIP, c.wantPort)
		}
	}
}
