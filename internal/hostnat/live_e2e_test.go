package hostnat

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestProbeLive is an opt-in end-to-end check against the real Docker Engine
// socket and host. It is skipped unless TUNNELDECK_LIVE_DOCKER=1 and the
// socket exists, so it never runs in normal CI.
func TestProbeLive(t *testing.T) {
	if os.Getenv("TUNNELDECK_LIVE_DOCKER") != "1" {
		t.Skip("set TUNNELDECK_LIVE_DOCKER=1 to run the live collector check")
	}
	socket := os.Getenv("TUNNELDECK_DOCKER_SOCKET")
	if socket == "" {
		socket = DefaultSocket
	}
	if _, err := os.Stat(socket); err != nil {
		t.Skipf("docker socket %s unavailable: %v", socket, err)
	}
	c := New(socket)
	c.Timeout = 60 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := c.Probe(ctx)
	if err != nil {
		t.Fatalf("Probe failed: %v", err)
	}
	t.Logf("chain=%s exists=%v forward=%v collected_at=%s", res.Chain, res.Exists, res.ForwardEnabled, res.CollectedAt)
}

// TestApplyLive is an opt-in end-to-end check that applies then removes the
// TunnelDeck NAT chain on the real host. Skipped unless TUNNELDECK_LIVE_DOCKER=1.
func TestApplyLive(t *testing.T) {
	if os.Getenv("TUNNELDECK_LIVE_DOCKER") != "1" {
		t.Skip("set TUNNELDECK_LIVE_DOCKER=1 to run the live applier check")
	}
	socket := os.Getenv("TUNNELDECK_DOCKER_SOCKET")
	if socket == "" {
		socket = DefaultSocket
	}
	if _, err := os.Stat(socket); err != nil {
		t.Skipf("docker socket %s unavailable: %v", socket, err)
	}
	c := New(socket)
	c.Timeout = 60 * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	res, err := c.Apply(ctx, ApplyRequest{
		Enable:       true,
		Chain:        "TunnelDeck",
		Source:       "10.8.0.0/24",
		Destinations: []string{"172.16.30.0/24"},
		Forward:      true,
	})
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	t.Logf("after apply: chain=%s exists=%v forward=%v", res.Chain, res.Exists, res.ForwardEnabled)
	if !res.Exists {
		t.Fatal("expected chain to exist after apply")
	}
	// Clean up: disable removes the jump and tears the chain down.
	res, err = c.Apply(ctx, ApplyRequest{Enable: false, Chain: "TunnelDeck", Source: "10.8.0.0/24"})
	if err != nil {
		t.Fatalf("disable apply failed: %v", err)
	}
	if res.Exists {
		t.Fatal("expected chain to be gone after disable")
	}
}
