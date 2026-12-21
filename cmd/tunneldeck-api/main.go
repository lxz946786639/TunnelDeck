package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"ovpn-admin/internal/agentclient"
	"ovpn-admin/internal/auth"
	"ovpn-admin/internal/config"
	"ovpn-admin/internal/hostnat"
	"ovpn-admin/internal/httpapi"
	"ovpn-admin/internal/operations"
	"ovpn-admin/internal/serverconf"
	"ovpn-admin/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	db, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, cfg.MigrationsPath); err != nil {
		log.Fatal(err)
	}
	// Prime the global policy cache before any worker or request reads it.
	if err := db.PrimeSystemSettings(ctx); err != nil {
		log.Fatal(err)
	}
	authService := &auth.Service{Store: db, Config: cfg}
	if err := authService.Bootstrap(ctx); err != nil {
		log.Fatal(err)
	}
	if cfg.ServerConfPath != "" {
		if values, err := serverconf.Parse(cfg.ServerConfPath); err != nil {
			log.Printf("server config seed: parse %s failed: %v", cfg.ServerConfPath, err)
		} else if seeded, err := db.SeedDefaultServerConfig(ctx, values); err != nil {
			log.Printf("server config seed failed: %v", err)
		} else if seeded {
			log.Printf("server config: seeded initial revision from %s", cfg.ServerConfPath)
		}
	}
	agentClient := agentclient.Client{Network: "unix", Address: cfg.AgentSocket, Timeout: 15 * time.Second}
	worker := operations.NewWorker(db, operations.AgentExecutor{Agent: agentClient, Store: db}, cfg.OperationPoll, cfg.OperationLease)
	worker.Issuer = &operations.CertificateIssuer{Store: db, Agent: agentClient, Auth: authService}
	worker.Lifecycle = &operations.LifecycleExecutor{Store: db, Agent: agentClient, Auth: authService}
	worker.PolicyApply = &operations.PolicyApplyExecutor{Store: db, Agent: agentClient}
	worker.ServerConfigApply = &operations.ServerConfigApplyExecutor{Store: db, Agent: agentClient}
	worker.ServerConfigRollback = &operations.ServerConfigRollbackExecutor{Store: db, Agent: agentClient}
	worker.NetworkApply = &operations.NetworkApplyExecutor{Store: db, Agent: agentClient}
	worker.NetworkNatApply = &operations.NetworkNatApplyExecutor{Store: db, HostNAT: hostnat.New(cfg.DockerSocket)}
	worker.BackupRestore = &operations.BackupRestoreExecutor{Store: db, Agent: agentClient, Config: cfg}
	worker.ServiceRestart = &operations.ServiceRestartExecutor{Store: db, Agent: agentClient}
	go worker.Run(ctx)
	collector := &operations.Collector{Store: db, Agent: agentClient, Interval: 15 * time.Second}
	go collector.Run(ctx)
	alerter := &operations.Alerter{Store: db, Interval: 60 * time.Second}
	go alerter.Run(ctx)
	expiryWorker := &operations.ExpiryWorker{Store: db, Agent: agentClient, Interval: time.Minute}
	go expiryWorker.Run(ctx)
	retentionWorker := &operations.RetentionWorker{Store: db, Interval: time.Hour, BackupPath: cfg.BackupPath}
	go retentionWorker.Run(ctx)
	server := &http.Server{Addr: cfg.APIListen, Handler: httpapi.NewServer(cfg, db, agentClient).Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("tunneldeck-api listening on %s", cfg.APIListen)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
