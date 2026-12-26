package hostroute

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReconcileOnceRepairsStaleRoute(t *testing.T) {
	var gotPrefix, gotVia, gotDev string
	setCalls := 0
	g := Guardian{
		Container: "tunneldeck-openvpn",
		ContainerIP: func(ctx context.Context, container string) (string, error) {
			if container != "tunneldeck-openvpn" {
				t.Fatalf("unexpected container %q", container)
			}
			return "192.168.0.4", nil
		},
		Lookup: func(prefix string) (RouteState, error) {
			if prefix != DefaultSubnet {
				t.Fatalf("unexpected prefix %q", prefix)
			}
			return RouteState{Via: "192.168.0.5", Dev: "br-0f48c06df73a"}, nil
		},
		Set: func(prefix, via, dev string) error {
			setCalls++
			gotPrefix, gotVia, gotDev = prefix, via, dev
			return nil
		},
	}
	if err := g.ReconcileOnce(context.Background()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	if setCalls != 1 {
		t.Fatalf("expected 1 Set call, got %d", setCalls)
	}
	if gotPrefix != DefaultSubnet || gotVia != "192.168.0.4" || gotDev != "br-0f48c06df73a" {
		t.Fatalf("unexpected Set args: %q %q %q", gotPrefix, gotVia, gotDev)
	}
	if g.Successes != 1 {
		t.Fatalf("expected Successes=1, got %d", g.Successes)
	}
}

func TestReconcileOnceNoOpWhenCorrect(t *testing.T) {
	setCalls := 0
	g := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "192.168.0.4", nil },
		Lookup:      func(prefix string) (RouteState, error) { return RouteState{Via: "192.168.0.4", Dev: "br-x"}, nil },
		Set: func(prefix, via, dev string) error {
			setCalls++
			return nil
		},
	}
	if err := g.ReconcileOnce(context.Background()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	if setCalls != 0 {
		t.Fatalf("expected no Set call, got %d", setCalls)
	}
	if g.Successes != 0 {
		t.Fatalf("expected Successes=0, got %d", g.Successes)
	}
}

func TestReconcileOnceMissingRouteUsesNoDev(t *testing.T) {
	var gotDev string
	g := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "192.168.0.9", nil },
		Lookup:      func(prefix string) (RouteState, error) { return RouteState{}, nil },
		Set: func(prefix, via, dev string) error {
			gotDev = dev
			return nil
		},
	}
	if err := g.ReconcileOnce(context.Background()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	if gotDev != "" {
		t.Fatalf("expected empty dev for missing route, got %q", gotDev)
	}
}

func TestReconcileOnceErrorsPropagate(t *testing.T) {
	g := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) {
			return "", errors.New("no such container")
		},
		Lookup: func(prefix string) (RouteState, error) { return RouteState{}, nil },
		Set:    func(prefix, via, dev string) error { return nil },
	}
	if err := g.ReconcileOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "no such container") {
		t.Fatalf("expected container-ip error, got %v", err)
	}
	g2 := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "not-an-ip", nil },
		Lookup:      func(prefix string) (RouteState, error) { return RouteState{}, nil },
		Set:         func(prefix, via, dev string) error { return nil },
	}
	if err := g2.ReconcileOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "not a valid IPv4") {
		t.Fatalf("expected invalid-ip error, got %v", err)
	}
	g3 := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "192.168.0.4", nil },
		Lookup:      func(prefix string) (RouteState, error) { return RouteState{}, errors.New("ip failed") },
		Set:         func(prefix, via, dev string) error { return nil },
	}
	if err := g3.ReconcileOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "ip failed") {
		t.Fatalf("expected lookup error, got %v", err)
	}
	g4 := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "192.168.0.4", nil },
		Lookup:      func(prefix string) (RouteState, error) { return RouteState{Via: "192.168.0.5"}, nil },
		Set:         func(prefix, via, dev string) error { return errors.New("permission denied") },
	}
	if err := g4.ReconcileOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("expected set error, got %v", err)
	}
}

func TestGuardianRunRequiresDeps(t *testing.T) {
	g := Guardian{}
	if err := g.Run(context.Background()); err == nil {
		t.Fatal("expected error for missing deps")
	}
}

func TestGuardianRunStopsAfterSuccesses(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	g := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			calls++
			if calls == 1 {
				return "192.168.0.5", nil // stale
			}
			return "192.168.0.4", nil // repaired
		},
		Container:        "tunneldeck-openvpn",
		Lookup:           func(prefix string) (RouteState, error) { return RouteState{Via: "192.168.0.5"}, nil },
		Set:              func(prefix, via, dev string) error { return nil },
		Interval:         time.Millisecond,
		StopAfterSuccess: 1,
	}
	done := make(chan error, 1)
	go func() { done <- g.Run(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after StopAfterSuccess")
	}
}

func TestParseRouteLine(t *testing.T) {
	cases := []struct {
		in   string
		want RouteState
	}{
		{"10.8.0.0/24 via 192.168.0.5 dev br-0f48c06df73a \n", RouteState{Via: "192.168.0.5", Dev: "br-0f48c06df73a"}},
		{"10.8.0.0/24 dev br-0f48c06df73a proto kernel scope link src 192.168.0.1 \n", RouteState{Dev: "br-0f48c06df73a"}},
		{"10.8.0.0/24 via 192.168.0.4 \n", RouteState{Via: "192.168.0.4"}},
		{"", RouteState{}},
	}
	for _, tc := range cases {
		got := parseRouteLine(tc.in)
		if got != tc.want {
			t.Fatalf("parseRouteLine(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestReconcileOnceUsesSubnetFunc(t *testing.T) {
	var gotPrefix string
	g := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "192.168.0.4", nil },
		Lookup: func(prefix string) (RouteState, error) {
			gotPrefix = prefix
			return RouteState{Via: "192.168.0.5"}, nil
		},
		Set: func(prefix, via, dev string) error { return nil },
		SubnetFunc: func() (string, error) { return "10.9.0.0/24", nil },
	}
	if err := g.ReconcileOnce(context.Background()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	if gotPrefix != "10.9.0.0/24" {
		t.Fatalf("expected route managed for 10.9.0.0/24, got %q", gotPrefix)
	}
}

func TestReconcileOnceSubnetFuncErrorFallsBackToDefault(t *testing.T) {
	var gotPrefix string
	g := Guardian{
		ContainerIP: func(ctx context.Context, container string) (string, error) { return "192.168.0.4", nil },
		Lookup: func(prefix string) (RouteState, error) {
			gotPrefix = prefix
			return RouteState{Via: "192.168.0.5"}, nil
		},
		Set:        func(prefix, via, dev string) error { return nil },
		SubnetFunc: func() (string, error) { return "", errors.New("missing file") },
	}
	if err := g.ReconcileOnce(context.Background()); err != nil {
		t.Fatalf("ReconcileOnce: %v", err)
	}
	if gotPrefix != DefaultSubnet {
		t.Fatalf("expected fallback to %q, got %q", DefaultSubnet, gotPrefix)
	}
}

func TestParseSubnetFromServerConf(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/server.conf.active"
	body := "# comment\nport 1194\nserver 10.9.0.0 255.255.255.0\nkeepalive 10 60\n"
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := ParseSubnetFromServerConf(path)
	if err != nil {
		t.Fatalf("ParseSubnetFromServerConf: %v", err)
	}
	if got != "10.9.0.0/24" {
		t.Fatalf("got %q, want 10.9.0.0/24", got)
	}
	if _, err := ParseSubnetFromServerConf(dir + "/missing.conf"); err == nil {
		t.Fatal("expected error for missing file")
	}
	badPath := dir + "/bad.conf"
	if err := os.WriteFile(badPath, []byte("port 1194\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseSubnetFromServerConf(badPath); err == nil {
		t.Fatal("expected error when server directive is absent")
	}
}
