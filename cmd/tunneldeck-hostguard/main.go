package main

import (
	"context"
	"log"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/hostguard"
	"tunneldeck-openvpn/internal/hostroute"
)

// activeConfPath is the shared-volume location where the agent publishes the
// live OpenVPN configuration; the host-route guardian reads the `server`
// directive from it so host routes follow subnet changes made through the
// console. Override with TUNNELDECK_HOST_ROUTE_CONF for tests/alt layouts.
const activeConfPath = "/run/tunneldeck/server.conf.active"

func main() {
	cfg, err := config.LoadAgent()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	interval := cfg.HostRouteInterval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	guardian := hostroute.Guardian{
		Container:      cfg.HostRouteContainer,
		ContainerIP:    hostroute.DockerIP(dockerSocketPath(cfg)),
		Lookup:         hostroute.HostRoute,
		Set:            hostroute.HostRouteSet,
		Interval:       interval,
		Logger:         func(ctx context.Context, format string, args ...any) { log.Printf(format, args...) },
		InitialGrace:   3 * time.Second,
		FailureBackoff: interval,
		SubnetFunc:     subnetResolver(cfg),
	}
	log.Printf("tunneldeck-hostguard: starting (interval=%s, container=%s)", interval, cfg.HostRouteContainer)
	if err := hostguard.Run(ctx, interval, 999, 999, hostguard.DefaultChown, func(ctx context.Context) error {
		return guardian.ReconcileOnce(ctx)
	}); err != nil {
		log.Fatal(err)
	}
}

// subnetResolver decides where the managed VPN subnet comes from, in order of
// preference: an explicit TUNNELDECK_HOST_ROUTE_SUBNET override, then the
// `server` directive of the live server.conf.active on the shared volume.
// Returning an error makes the guardian fall back to hostroute.DefaultSubnet.
func subnetResolver(cfg config.Config) func() (string, error) {
	if cfg.HostRouteSubnet != "" {
		static := cfg.HostRouteSubnet
		return func() (string, error) {
			if _, err := netip.ParsePrefix(static); err != nil {
				return "", err
			}
			return static, nil
		}
	}
	confPath := os.Getenv("TUNNELDECK_HOST_ROUTE_CONF")
	if confPath == "" {
		confPath = activeConfPath
	}
	return func() (string, error) {
		return hostroute.ParseSubnetFromServerConf(confPath)
	}
}

// dockerSocketPath resolves the Docker Engine API socket used by the
// host-route guardian. An explicit TUNNELDECK_DOCKER_SOCKET override wins.
func dockerSocketPath(cfg config.Config) string {
	if cfg.DockerSocket != "" {
		return cfg.DockerSocket
	}
	return "/var/run/docker.sock"
}
