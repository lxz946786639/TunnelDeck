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
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"time"
)

// DefaultSubnet is the fallback OpenVPN server subnet, matching the shipped
// server.conf template (`server 10.9.8.0 255.255.255.0`). The live subnet is
// whatever the active server configuration declares; see Guardian.SubnetFunc
// and ParseSubnetFromServerConf.
const DefaultSubnet = "10.9.8.0/24"

// ParseSubnetFromServerConf reads an OpenVPN server.conf-style file and
// extracts the `server <network> <mask>` directive as a CIDR prefix
// (e.g. "10.9.0.0/24"). It errors when the directive is missing or the mask
// is not a contiguous IPv4 netmask.
func ParseSubnetFromServerConf(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 3 || fields[0] != "server" {
			continue
		}
		prefix, err := maskToPrefix(fields[2])
		if err != nil {
			return "", fmt.Errorf("server directive mask %q: %w", fields[2], err)
		}
		addr, addrErr := netip.ParseAddr(fields[1])
		if addrErr != nil || !addr.Is4() {
			return "", fmt.Errorf("server directive network %q is not a valid IPv4 address", fields[1])
		}
		network, netErr := netip.ParsePrefix(fmt.Sprintf("%s/%d", addr.String(), prefix))
		if netErr != nil {
			return "", netErr
		}
		return network.String(), nil
	}
	return "", fmt.Errorf("no server directive in %s", path)
}

// maskToPrefix converts a dotted-quad netmask into a prefix length and
// rejects non-contiguous masks.
func maskToPrefix(mask string) (int, error) {
	addr, err := netip.ParseAddr(mask)
	if err != nil || !addr.Is4() {
		return 0, fmt.Errorf("invalid netmask %q", mask)
	}
	bits := 0
	seenZero := false
	for _, b := range addr.AsSlice() {
		switch {
		case seenZero && b != 0:
			return 0, fmt.Errorf("netmask %s is not contiguous", mask)
		case b == 0xff:
			bits += 8
		case b == 0x00:
			seenZero = true
		default:
			for shift := 7; shift >= 0; shift-- {
				if b&(1<<uint(shift)) != 0 {
					if seenZero {
						return 0, fmt.Errorf("netmask %s is not contiguous", mask)
					}
					bits++
				} else {
					seenZero = true
				}
			}
		}
	}
	return bits, nil
}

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
	// SubnetFunc resolves the VPN subnet to manage on every reconcile. When
	// nil (or when it fails), DefaultSubnet is used so a missing or broken
	// active configuration never stalls route repair entirely.
	SubnetFunc func() (string, error)
}

// currentSubnet resolves the subnet for this reconcile round, falling back to
// DefaultSubnet when no SubnetFunc is configured or resolution fails.
func (g *Guardian) currentSubnet(ctx context.Context) string {
	if g.SubnetFunc == nil {
		return DefaultSubnet
	}
	resolved, err := g.SubnetFunc()
	if err != nil {
		g.log(ctx, "hostroute: subnet resolution failed (%v); using default %s", err, DefaultSubnet)
		return DefaultSubnet
	}
	if _, err := netip.ParsePrefix(resolved); err != nil {
		g.log(ctx, "hostroute: resolved subnet %q invalid (%v); using default %s", resolved, err, DefaultSubnet)
		return DefaultSubnet
	}
	return resolved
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
	subnet := g.currentSubnet(ctx)
	ip, err := g.ContainerIP(ctx, g.Container)
	if err != nil {
		return fmt.Errorf("resolve container ip: %w", err)
	}
	if net.ParseIP(ip) == nil {
		return fmt.Errorf("container ip %q is not a valid IPv4 address", ip)
	}
	route, err := g.Lookup(subnet)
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
		if err := g.Set(subnet, ip, ""); err != nil {
			return fmt.Errorf("install host route %s via %s: %w", subnet, ip, err)
		}
	} else if dev != "" {
		if err := g.Set(subnet, ip, dev); err != nil {
			return fmt.Errorf("replace host route %s via %s dev %s: %w", subnet, ip, dev, err)
		}
	} else {
		if err := g.Set(subnet, ip, ""); err != nil {
			return fmt.Errorf("replace host route %s via %s: %w", subnet, ip, err)
		}
	}
	g.Successes++
	g.log(ctx, "hostroute: repaired host route %s via %s", subnet, ip)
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
