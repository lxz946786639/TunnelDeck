package httpapi

import (
	"context"
	"log"
	"sync"
	"time"

	"tunneldeck-openvpn/internal/hostprobe"
)

// hostIPRetryInterval bounds how often a failed probe is retried. A failed
// probe (missing docker.sock, collector image not built, etc.) keeps the
// default endpoint unavailable, but the console should not hammer the Docker
// socket on every page load.
const hostIPRetryInterval = 5 * time.Minute

// HostIPResolver caches the host's primary IPv4 address, discovered by the
// netprobe collector at runtime. The first probe runs asynchronously in the
// background (Start) so API startup is never blocked; later lookups refresh
// lazily at most every hostIPRetryInterval after a failure.
type HostIPResolver struct {
	collector hostprobe.Collector

	mu          sync.Mutex
	value       string
	probed      bool
	probing     bool
	lastAttempt time.Time
}

func NewHostIPResolver(collector hostprobe.Collector) *HostIPResolver {
	return &HostIPResolver{collector: collector}
}

// Start kicks off the initial probe in the background. It never blocks and
// never fails the caller; probe problems are logged and retried lazily.
func (h *HostIPResolver) Start(ctx context.Context) {
	if h == nil || h.collector == nil {
		return
	}
	go h.ensure(context.WithoutCancel(ctx), false)
}

// MaybeRefresh triggers a rate-limited re-probe without blocking the caller.
// Request-scoped contexts are detached so a finished HTTP request cannot
// cancel an in-flight probe.
func (h *HostIPResolver) MaybeRefresh() {
	if h == nil || h.collector == nil {
		return
	}
	h.ensure(context.Background(), false)
}

// Value returns the cached host IP, or "" when unknown. Safe for concurrent
// use.
func (h *HostIPResolver) Value() string {
	if h == nil {
		return ""
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.value
}

// ensure starts a probe when one is needed: nothing cached yet, or a previous
// attempt failed and hostIPRetryInterval has elapsed. force bypasses the
// rate limit.
func (h *HostIPResolver) ensure(ctx context.Context, force bool) {
	h.mu.Lock()
	if h.value != "" || h.probing {
		h.mu.Unlock()
		return
	}
	if !force && h.probed && time.Since(h.lastAttempt) < hostIPRetryInterval {
		h.mu.Unlock()
		return
	}
	h.probing = true
	h.lastAttempt = time.Now()
	h.mu.Unlock()

	go func() {
		defer func() {
			h.mu.Lock()
			h.probing = false
			// Mark the attempt as done whether it succeeded or not, so the
			// rate limit below applies to failures too.
			h.probed = true
			h.mu.Unlock()
		}()
		result, err := h.collector.InstallAndCollect(ctx)
		if err != nil {
			log.Printf("host ip probe failed: %v", err)
			return
		}
		if result.HostIP == "" {
			log.Printf("host ip probe: collector reported no usable IPv4")
			return
		}
		h.mu.Lock()
		h.value = result.HostIP
		h.mu.Unlock()
	}()
}
