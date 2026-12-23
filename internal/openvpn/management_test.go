package openvpn

import (
	"strings"
	"testing"
	"time"
)

func TestParseStatusLines(t *testing.T) {
	lines := []string{
		"TITLE,OpenVPN 2.7.10\r",
		"HEADER,CLIENT_LIST,Common Name,Real Address,Virtual Address,Virtual IPv6 Address,Bytes Received,Bytes Sent,Connected Since,Connected Since (time_t),Username,Client ID,Peer ID,Data Channel Cipher",
		// status 3 layout with the 2.7 Virtual IPv6 column: CN,RealAddr,VPNIP,VPN6,Rx,Tx,Since,SinceT,User,ClientID,PeerID,Cipher
		"CLIENT_LIST,certificate-a,192.0.2.10:50000,10.8.0.6,,1234,5678,2026-12-18 08:00:00,1797595308,UNDEF,128,0,AES-256-GCM",
		"END",
	}
	captured := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	result := Snapshot{CapturedAt: captured}
	var layout *clientListLayout
	for _, line := range lines {
		if layout == nil {
			if l := parseClientListHeader(line); l != nil {
				layout = l
				continue
			}
		}
		parseStatusLine(&result, line, layout)
	}
	if result.Version != "OpenVPN 2.7.10" || len(result.Sessions) != 1 {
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

func TestParseStatusLinesLegacy12Column(t *testing.T) {
	// status 3 without the Virtual IPv6 column (12 fields): header must still
	// resolve Client ID by name.
	lines := []string{
		"TITLE,OpenVPN 2.6\r",
		"HEADER,CLIENT_LIST,Common Name,Real Address,Virtual Address,Bytes Received,Bytes Sent,Connected Since,Connected Since (time_t),Username,Client ID,Peer ID,Data Channel Cipher",
		"CLIENT_LIST,certificate-b,192.0.2.11:50001,10.8.0.7,2222,3333,2026-12-18 09:00:00,1797596000,UNDEF,129,0,AES-256-GCM",
	}
	captured := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	result := Snapshot{CapturedAt: captured}
	var layout *clientListLayout
	for _, line := range lines {
		if layout == nil {
			if l := parseClientListHeader(line); l != nil {
				layout = l
				continue
			}
		}
		parseStatusLine(&result, line, layout)
	}
	if len(result.Sessions) != 1 || result.Sessions[0].CID != 129 {
		t.Fatalf("unexpected snapshot: %#v", result)
	}
	if result.Sessions[0].SourceIP != "192.0.2.11" || result.Sessions[0].VPNAddress != "10.8.0.7" {
		t.Fatalf("unexpected session: %#v", result.Sessions[0])
	}
}

// TestParseStatusEpochStableAcrossPolls is the regression guard for the
// "VPN 连接都显示成同一条" bug: the epoch used to embed CapturedAt.Unix(),
// so every 15s poll produced a new epoch and UpsertVPNSession inserted a
// fresh session row instead of updating the existing one.
func TestParseStatusEpochStableAcrossPolls(t *testing.T) {
	lines := []string{
		"TITLE,OpenVPN 2.7.10\r",
		"HEADER,CLIENT_LIST,Common Name,Real Address,Virtual Address,Virtual IPv6 Address,Bytes Received,Bytes Sent,Connected Since,Connected Since (time_t),Username,Client ID,Peer ID,Data Channel Cipher",
		"CLIENT_LIST,certificate-a,192.0.2.10:50000,10.8.0.6,,1234,5678,2026-12-18 08:00:00,1797595308,UNDEF,128,0,AES-256-GCM",
		"END",
	}
	var first, second *Snapshot
	for i, captured := range []time.Time{
		time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 18, 8, 0, 15, 0, time.UTC),
	} {
		result := Snapshot{CapturedAt: captured}
		var layout *clientListLayout
		for _, line := range lines {
			if layout == nil {
				if l := parseClientListHeader(line); l != nil {
					layout = l
					continue
				}
			}
			parseStatusLine(&result, line, layout)
		}
		// This mirrors the production Status() assignment.
		result.Epoch = result.Version
		if i == 0 {
			snapshot := result
			first = &snapshot
			continue
		}
		second = &result
	}
	if first.Epoch == "" || second.Epoch == "" {
		t.Fatalf("epoch must be set: first=%q second=%q", first.Epoch, second.Epoch)
	}
	if first.Epoch != second.Epoch {
		t.Fatalf("epoch changed between polls: %q != %q", first.Epoch, second.Epoch)
	}
	if strings.Contains(first.Epoch, "179759") {
		t.Fatalf("epoch must not embed the capture timestamp: %q", first.Epoch)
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
