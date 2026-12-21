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
	log.Printf("tunneldeck-agent listening on %s", cfg.AgentSocket)
	if err := agentprotocol.Serve(ctx, "unix", cfg.AgentSocket, agent.Server{Config: cfg}); err != nil {
		log.Fatal(err)
	}
}
