// Package hostroute keeps the host's route to the OpenVPN subnet pointed at
// the OpenVPN container's current bridge IP.
//
// The OpenVPN server runs inside a bridge-network container: the VPN subnet
// (tun0) exists only inside that container's network namespace, so the host
// needs an explicit route to it (installed by the NAT applier, see
// deploy/natprobe.sh). Docker reassigns container IP addresses whenever a
// container is recreated, and the host route then silently points at a stale
// address: the host can no longer route return traffic back to VPN clients,
// which shows up as "VPN connected but business network unreachable".
//
// The Guardian resolves the container's current IP periodically and repairs
// the route when it drifts, so no manual NAT re-apply is needed after a
// container recreate. Container inspection goes through the Docker Engine API
// over the unix socket (pure Go, no docker CLI dependency), matching how the
// API-side hostnat collector talks to the same socket.
package hostroute

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// Subnet is the OpenVPN server subnet (server.conf `server 10.8.0.0
// 255.255.255.0`). It is fixed by the server configuration; the guardian only
// ever manages the route for this exact prefix.
const Subnet = "10.8.0.0/24"

// ContainerIP resolves the IPv4 address of a container. Injected in tests.
type ContainerIP func(ctx context.Context, container string) (string, error)

// RouteState is a parsed main-table route to a prefix.
type RouteState struct {
	Via string // next-hop gateway ("via <ip>"), empty when on-link
	Dev string // e.g. "br-0f48c06df73a"
}

// RouteLookup returns the current main-table route for a prefix. Injected in
// tests.
type RouteLookup func(prefix string) (RouteState, error)

// RouteSetter installs or replaces a main-table route. Injected in tests.
type RouteSetter func(prefix, via, dev string) error

// Guardian is the host-route reconcile loop.
type Guardian struct {
	Container        string
	ContainerIP      ContainerIP
	Lookup           RouteLookup
	Set              RouteSetter
	Interval         time.Duration
	Logger           func(ctx context.Context, format string, args ...any)
	InitialGrace     time.Duration // skip reconciliation until the network settles
	FailureBackoff   time.Duration // extra sleep after an error round
	StopAfterSuccess int           // test hook: stop the loop after N successful reconciles (0 = run forever)
	Successes        int           // counter for StopAfterSuccess
}

func (g *Guardian) log(ctx context.Context, format string, args ...any) {
	if g.Logger != nil {
		g.Logger(ctx, format, args...)
	}
}

// Run reconciles the route every Interval until ctx is cancelled. It never
// returns an error: failures are logged and retried (the loop is a
// self-healing background task).
func (g *Guardian) Run(ctx context.Context) error {
	if g.ContainerIP == nil || g.Lookup == nil || g.Set == nil {
		return errors.New("hostroute: Guardian requires ContainerIP, Lookup and Set")
	}
	interval := g.Interval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	// Wait for the container network to settle before the first reconcile so
	// a just-started agent does not fight a half-attached container.
	if g.InitialGrace > 0 {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(g.InitialGrace):
		}
	}
	for {
		if err := g.ReconcileOnce(ctx); err != nil {
			g.log(ctx, "hostroute: reconcile failed: %v", err)
			if g.FailureBackoff > 0 {
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(g.FailureBackoff):
				}
			}
		}
		if g.StopAfterSuccess > 0 && g.Successes >= g.StopAfterSuccess {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

// ReconcileOnce compares the current route with the container's live IP and
// repairs drift. It is the unit under test; Run wraps it in the loop.
func (g *Guardian) ReconcileOnce(ctx context.Context) error {
	ip, err := g.ContainerIP(ctx, g.Container)
	if err != nil {
		return fmt.Errorf("resolve container ip: %w", err)
	}
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("container ip %q is not a valid IPv4 address", ip)
	}
	route, err := g.Lookup(Subnet)
	if err != nil {
		return fmt.Errorf("inspect host route: %w", err)
	}
	if route.Via == ip {
		return nil // already correct
	}
	dev := route.Dev
	if route.Via == "" && route.Dev == "" {
		// No route at all: let the kernel pick the egress device (the docker
		// bridge) by resolving the gateway on-link.
		if err := g.Set(Subnet, ip, ""); err != nil {
			return fmt.Errorf("install host route %s via %s: %w", Subnet, ip, err)
		}
	} else if dev != "" {
		if err := g.Set(Subnet, ip, dev); err != nil {
			return fmt.Errorf("replace host route %s via %s dev %s: %w", Subnet, ip, dev, err)
		}
	} else {
		if err := g.Set(Subnet, ip, ""); err != nil {
			return fmt.Errorf("replace host route %s via %s: %w", Subnet, ip, err)
		}
	}
	g.Successes++
	g.log(ctx, "hostroute: repaired host route %s via %s", Subnet, ip)
	return nil
}

// DockerIP resolves a container's IPv4 address through the Docker Engine API
// over the given unix socket (GET /containers/{name}/json), the same socket
// and convention the API-side hostnat collector uses: the openvpn container
// is attached to exactly one bridge network, so its first network entry is
// the right one.
func DockerIP(socket string) ContainerIP {
	return func(ctx context.Context, name string) (string, error) {
		client := &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
		}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+name+"/json", nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("docker engine api %s: %w", name, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("docker engine api %s: unexpected status %d", name, resp.StatusCode)
		}
		var payload struct {
			NetworkSettings struct {
				Networks map[string]struct {
					IPAddress string `json:"IPAddress"`
				} `json:"Networks"`
			} `json:"NetworkSettings"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
			return "", fmt.Errorf("docker engine api %s: decode: %w", name, err)
		}
		for _, network := range payload.NetworkSettings.Networks {
			if network.IPAddress != "" {
				return network.IPAddress, nil
			}
		}
		return "", fmt.Errorf("docker engine api %s: no network IP address", name)
	}
}

// HostRoute reads the main-table route for prefix from `ip route show`.
func HostRoute(prefix string) (RouteState, error) {
	out, err := exec.Command("ip", "route", "show", prefix).Output()
	if err != nil {
		// `ip route show <prefix>` exits non-zero when the route is absent;
		// treat an empty result as "no route" rather than an error.
		if len(out) == 0 {
			return RouteState{}, nil
		}
		return RouteState{}, fmt.Errorf("ip route show %s: %w", prefix, err)
	}
	return parseRouteLine(string(out)), nil
}

func parseRouteLine(text string) RouteState {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	state := RouteState{}
	fields := strings.Fields(line)
	for i := 0; i < len(fields); i++ {
		switch fields[i] {
		case "via":
			if i+1 < len(fields) {
				state.Via = fields[i+1]
				i++
			}
		case "dev":
			if i+1 < len(fields) {
				state.Dev = fields[i+1]
				i++
			}
		}
	}
	return state
}

// HostRouteSet installs or replaces the route with `ip route replace <prefix>
// via <ip> [dev <dev>]`.
func HostRouteSet(prefix, via, dev string) error {
	args := []string{"route", "replace", prefix, "via", via}
	if dev != "" {
		args = append(args, "dev", dev)
	}
	out, err := exec.Command("ip", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("ip %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
