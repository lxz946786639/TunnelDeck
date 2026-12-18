package openvpn

import (
	"testing"
	"time"
)

func TestParseStatusLines(t *testing.T) {
	lines := []string{
		"TITLE,OpenVPN 2.7.10",
		"CLIENT_LIST,device-a,192.0.2.10:50000,10.8.0.6,0,1234,5678,2026-12-18 08:00:00,7,1",
		"END",
	}
	result := Snapshot{CapturedAt: time.Now().UTC()}
	for _, line := range lines {
		parseStatusLine(&result, line)
	}
	if result.Epoch != "OpenVPN 2.7.10" || len(result.Sessions) != 1 {
		t.Fatalf("unexpected snapshot: %#v", result)
	}
	if result.Sessions[0].CID != 7 || result.Sessions[0].BytesIn != 1234 || result.Sessions[0].BytesOut != 5678 {
		t.Fatalf("unexpected session: %#v", result.Sessions[0])
	}
}
