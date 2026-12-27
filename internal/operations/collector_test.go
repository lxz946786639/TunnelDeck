package operations

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"tunneldeck-openvpn/internal/openvpn"
)

// fakeStatusAgent is a test double for the agent RPC surface used by the
// collector.
type fakeStatusAgent struct {
	snapshot openvpn.Snapshot
}

func (f *fakeStatusAgent) ReadStatus(ctx context.Context, requestID string) (any, error) {
	return f.snapshot, nil
}

func (f *fakeStatusAgent) ReadHookEvents(ctx context.Context, requestID string) (any, error) {
	return hookEventsPayload{}, nil
}

func TestIsUnattributedPlaceholder(t *testing.T) {
	cases := []struct {
		name string
		cn   string
		want bool
	}{
		{"openvpn placeholder", "UNDEF", true},
		{"empty", "", true},
		{"whitespace", "   ", true},
		{"authenticated cn", "ikun-temp", false},
		{"temp cn", "td-dev-0ddc1e84", false},
		{"lowercase kept", "undef", false},
	}
	for _, tc := range cases {
		if got := isUnattributedPlaceholder(tc.cn); got != tc.want {
			t.Errorf("%s: isUnattributedPlaceholder(%q) = %v, want %v", tc.name, tc.cn, got, tc.want)
		}
	}
}

// TestCollectSkipsUnattributedSessions verifies that placeholder connections
// (OpenVPN reports "UNDEF" or an empty common name for connections that never
// completed authentication) are not persisted as sessions or traffic samples,
// while an authenticated session in the same snapshot is recorded normally.
// Gated on the shared test database like the other DB-backed operations tests.
func TestCollectSkipsUnattributedSessions(t *testing.T) {
	db, st := trafficTestDB(t)
	ctx := context.Background()
	epoch := "collector-test-" + uuid.NewString()[:8]
	agent := &fakeStatusAgent{snapshot: openvpn.Snapshot{
		Epoch:      epoch,
		CapturedAt: time.Now().UTC(),
		Sessions: []openvpn.Session{
			{CID: 1, CommonName: "ikun-temp", RealAddress: "172.16.30.227:51696", SourceIP: "10.9.8.2", VPNAddress: "10.9.8.2", StartedAt: "2026-12-27 20:19:00", BytesIn: 87040, BytesOut: 238592},
			{CID: 2, CommonName: "UNDEF", RealAddress: "172.31.0.1:0"},
			{CID: 3, CommonName: "", RealAddress: "172.31.0.1:0"},
		},
	}}
	c := &Collector{Store: st, Agent: agent}
	if err := c.collect(ctx); err != nil {
		t.Fatalf("collect: %v", err)
	}

	var names []string
	rows, err := db.QueryContext(ctx, `SELECT common_name FROM vpn_sessions WHERE server_epoch = $1 ORDER BY connection_id`, epoch)
	if err != nil {
		t.Fatalf("query sessions: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cn string
		if err := rows.Scan(&cn); err != nil {
			t.Fatalf("scan session: %v", err)
		}
		names = append(names, cn)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate sessions: %v", err)
	}
	if len(names) != 1 || names[0] != "ikun-temp" {
		t.Fatalf("vpn_sessions for epoch = %v, want [ikun-temp]", names)
	}

	var samples int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traffic_samples WHERE epoch = $1`, epoch).Scan(&samples); err != nil {
		t.Fatalf("count samples: %v", err)
	}
	if samples != 1 {
		t.Fatalf("traffic_samples for epoch = %d, want 1", samples)
	}
}
