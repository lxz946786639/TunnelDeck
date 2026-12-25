package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/hostguard"
	"tunneldeck-openvpn/internal/hostroute"
)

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
	}
	log.Printf("tunneldeck-hostguard: starting (interval=%s, container=%s)", interval, cfg.HostRouteContainer)
	if err := hostguard.Run(ctx, interval, 999, 999, hostguard.DefaultChown, func(ctx context.Context) error {
		return guardian.ReconcileOnce(ctx)
	}); err != nil {
		log.Fatal(err)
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
