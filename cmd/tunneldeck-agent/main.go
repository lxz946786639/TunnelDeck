package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"ovpn-admin/internal/agent"
	"ovpn-admin/internal/agentprotocol"
	"ovpn-admin/internal/config"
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
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("tunneldeck-agent listening on %s", cfg.AgentSocket)
	if err := agentprotocol.Serve(ctx, "unix", cfg.AgentSocket, agent.Server{Config: cfg}); err != nil {
		log.Fatal(err)
	}
}
