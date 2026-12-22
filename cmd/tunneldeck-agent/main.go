package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"ovpn-admin/internal/agent"
	"ovpn-admin/internal/agentprotocol"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/hostroute"
	"ovpn-admin/internal/pki"
)

func main() {
	cfg, err := config.LoadAgent()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(cfg.AgentSocket), 0750); err != nil {
		log.Fatal(err)
	}
	_ = os.Remove(cfg.AgentSocket)
	// Fix PKI file permissions on startup: Easy-RSA 3.x creates files with
	// 0600/0700, but the OpenVPN process (user "nobody") needs to read them.
	// This ensures existing files from previous runs are also corrected.
	_ = (pki.Adapter{Binary: cfg.EasyRSABin, PKIDir: cfg.PKIPath}).FixPKIPermissions()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Host-route guardian: keeps the host route for the OpenVPN subnet pointed
	// at the openvpn container's current bridge IP. Docker reassigns container
	// IPs on every recreate; without this loop the route installed by the NAT
	// applier goes stale and all VPN-to-LAN return traffic silently dies.
	if cfg.HostRouteGuardian {
		guardian := hostroute.Guardian{
			Container:   cfg.HostRouteContainer,
			ContainerIP: hostroute.DockerIP(dockerSocketPath(cfg)),
			Lookup:      hostroute.HostRoute,
			Set:         hostroute.HostRouteSet,
			Interval:    cfg.HostRouteInterval,
			Logger:      func(ctx context.Context, format string, args ...any) { log.Printf(format, args...) },
			// Give the docker network a moment to settle when the agent starts
			// alongside the rest of the stack.
			InitialGrace:   3 * time.Second,
			FailureBackoff: cfg.HostRouteInterval,
		}
		go func() {
			if err := guardian.Run(ctx); err != nil {
				log.Printf("hostroute guardian stopped: %v", err)
			}
		}()
	}
	log.Printf("tunneldeck-agent listening on %s", cfg.AgentSocket)
	if err := agentprotocol.Serve(ctx, "unix", cfg.AgentSocket, agent.Server{Config: cfg}); err != nil {
		log.Fatal(err)
	}
}

// dockerSocketPath resolves the Docker Engine API socket used by the
// host-route guardian. The agent talks to the Docker CLI, which defaults to
// /var/run/docker.sock; an explicit TUNNELDECK_DOCKER_SOCKET override wins.
func dockerSocketPath(cfg config.Config) string {
	if cfg.DockerSocket != "" {
		return cfg.DockerSocket
	}
	return "/var/run/docker.sock"
}
