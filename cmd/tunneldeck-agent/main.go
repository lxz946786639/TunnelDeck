package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"tunneldeck-openvpn/internal/agent"
	"tunneldeck-openvpn/internal/agentprotocol"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/pki"
)

func main() {
	cfg, err := config.LoadAgent()
	if err != nil {
		log.Fatal(err)
	}
	adapter := pki.Adapter{Binary: cfg.EasyRSABin, PKIDir: cfg.PKIPath}
	if err := adapter.EnsurePKI(context.Background()); err != nil {
		log.Fatalf("initialize or validate PKI: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := os.MkdirAll(filepath.Dir(cfg.AgentSocket), 0750); err != nil {
		log.Fatal(err)
	}
	_ = os.Remove(cfg.AgentSocket)
	log.Printf("tunneldeck-agent listening on %s", cfg.AgentSocket)
	if err := agentprotocol.Serve(ctx, "unix", cfg.AgentSocket, agent.Server{Config: cfg}); err != nil {
		log.Fatal(err)
	}
}
