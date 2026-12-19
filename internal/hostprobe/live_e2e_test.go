package hostprobe

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestInstallAndCollectLive is an opt-in end-to-end check against the real
// Docker Engine socket. It is skipped unless TUNNELDECK_LIVE_DOCKER=1 and the
// socket exists, so it never runs in normal CI.
func TestInstallAndCollectLive(t *testing.T) {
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
	res, err := c.InstallAndCollect(ctx)
	if err != nil {
		t.Fatalf("InstallAndCollect failed: %v", err)
	}
	t.Logf("routes=%v dns=%v collected_at=%s sha256=%s", res.Routes, res.DNS, res.CollectedAt, res.SHA256)
	if len(res.Routes) == 0 && len(res.DNS) == 0 {
		t.Logf("warning: collector returned no routes and no dns")
	}
}
