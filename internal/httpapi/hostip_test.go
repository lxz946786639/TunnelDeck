package httpapi

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"tunneldeck-openvpn/internal/hostprobe"
)

type stubHostProbe struct {
	mu      sync.Mutex
	calls   int
	result  hostprobe.Result
	err     error
	entered chan struct{}
	release chan struct{}
}

func (s *stubHostProbe) InstallAndCollect(ctx context.Context) (hostprobe.Result, error) {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	if s.entered != nil {
		select {
		case s.entered <- struct{}{}:
		default:
		}
	}
	if s.release != nil {
		<-s.release
	}
	return s.result, s.err
}

func (s *stubHostProbe) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func waitForHostIP(t *testing.T, resolver *HostIPResolver, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if resolver.Value() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("host IP = %q, want %q", resolver.Value(), want)
}

// waitHostIPSettled blocks until no probe is in flight and at least one
// attempt has completed, so subsequent rate-limit assertions are
// deterministic instead of racing the background goroutine.
func waitHostIPSettled(t *testing.T, resolver *HostIPResolver) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resolver.mu.Lock()
		done := !resolver.probing && resolver.probed
		resolver.mu.Unlock()
		if done {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("host IP probe did not settle")
}

func TestHostIPResolverStartCachesValue(t *testing.T) {
	stub := &stubHostProbe{result: hostprobe.Result{HostIP: "172.16.30.227"}}
	resolver := NewHostIPResolver(stub)
	if resolver.Value() != "" {
		t.Fatalf("initial value = %q, want empty", resolver.Value())
	}
	resolver.Start(context.Background())
	waitForHostIP(t, resolver, "172.16.30.227")
	// Once cached, further refreshes must not re-probe.
	resolver.MaybeRefresh()
	resolver.MaybeRefresh()
	time.Sleep(50 * time.Millisecond)
	if got := stub.callCount(); got != 1 {
		t.Fatalf("collector calls = %d, want 1", got)
	}
}

func TestHostIPResolverFailureIsRateLimited(t *testing.T) {
	stub := &stubHostProbe{err: errors.New("docker socket unavailable")}
	resolver := NewHostIPResolver(stub)
	resolver.Start(context.Background())
	waitHostIPSettled(t, resolver)
	// Failures must not be retried on every request: the retry interval is
	// hostIPRetryInterval (5 minutes), far above this test's runtime.
	resolver.MaybeRefresh()
	resolver.MaybeRefresh()
	time.Sleep(50 * time.Millisecond)
	if got := stub.callCount(); got != 1 {
		t.Fatalf("collector calls after failures = %d, want 1 (rate limited)", got)
	}
	// force bypasses the rate limit.
	resolver.ensure(context.Background(), true)
	waitHostIPSettled(t, resolver)
	if got := stub.callCount(); got < 2 {
		t.Fatalf("collector calls = %d, want >=2 (forced probe)", got)
	}
	if resolver.Value() != "" {
		t.Fatalf("value after forced failure = %q, want empty", resolver.Value())
	}
}

func TestHostIPResolverNilIsSafe(t *testing.T) {
	var resolver *HostIPResolver
	resolver.Start(context.Background())
	resolver.MaybeRefresh()
	if resolver.Value() != "" {
		t.Fatal("nil resolver should report empty value")
	}
}

func TestHostIPResolverConcurrentProbe(t *testing.T) {
	stub := &stubHostProbe{
		result:  hostprobe.Result{HostIP: "192.0.2.50"},
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	resolver := NewHostIPResolver(stub)
	resolver.Start(context.Background())
	// While the first probe is still running, concurrent lookups must not
	// start a second collector run.
	select {
	case <-stub.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("probe never entered")
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resolver.MaybeRefresh()
			_ = resolver.Value()
		}()
	}
	wg.Wait()
	if got := stub.callCount(); got != 1 {
		t.Fatalf("collector calls = %d, want 1 (probe in flight)", got)
	}
	close(stub.release)
	waitForHostIP(t, resolver, "192.0.2.50")
}
