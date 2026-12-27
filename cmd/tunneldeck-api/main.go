package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"tunneldeck-openvpn/internal/agentclient"
	"tunneldeck-openvpn/internal/auth"
	"tunneldeck-openvpn/internal/config"
	"tunneldeck-openvpn/internal/hostnat"
	"tunneldeck-openvpn/internal/httpapi"
	"tunneldeck-openvpn/internal/leadership"
	"tunneldeck-openvpn/internal/operations"
	"tunneldeck-openvpn/internal/serverconf"
	"tunneldeck-openvpn/internal/store"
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
	// Migration, singleton bootstrap rows, and the policy cache must be serialized
	// across API replicas. The advisory lock is held on a dedicated connection
	// until every startup side effect has completed.
	if err := leadership.WithExclusiveLock(ctx, db.DB, "api-startup", func() error {
		if err := db.Migrate(ctx, cfg.MigrationsPath); err != nil {
			return err
		}
		if err := db.PrimeSystemSettings(ctx); err != nil {
			return err
		}
		if err := (&auth.Service{Store: db, Config: cfg}).Bootstrap(ctx); err != nil {
			return err
		}
		if queued, err := db.QueueLegacyTempCertificateMigrations(ctx); err != nil {
			log.Printf("temporary certificate name migration queue failed: %v", err)
		} else if queued > 0 {
			log.Printf("temporary certificate name migration queued: %d certificate(s)", queued)
		}
		if cfg.ServerConfPath != "" {
			if values, err := serverconf.Parse(cfg.ServerConfPath); err != nil {
				return fmt.Errorf("server config parse %s failed: %w", cfg.ServerConfPath, err)
			} else if _, err := serverconf.NormalizeValues(values); err != nil {
				return fmt.Errorf("server config %s violates deployment constraints: %w", cfg.ServerConfPath, err)
			} else if seeded, err := db.SeedDefaultServerConfig(ctx, values); err != nil {
				log.Printf("server config seed failed: %v", err)
			} else if seeded {
				log.Printf("server config: seeded initial revision from %s", cfg.ServerConfPath)
			}
		}
		if err := httpapi.SeedBundledClientPackages(ctx, db, cfg); err != nil {
			log.Printf("client installers seed failed: %v", err)
		}
		return nil
	}); err != nil {
		log.Fatal(err)
	}
	authService := &auth.Service{Store: db, Config: cfg}
	agentClient := agentclient.Client{Network: "unix", Address: cfg.AgentSocket, Timeout: 15 * time.Second}
	apiServer := httpapi.NewServer(cfg, db, agentClient)
	if apiServer.HostIP != nil {
		// Kick off the first host-IP probe in the background so the default
		// client endpoint becomes available as soon as the probe finishes.
		apiServer.HostIP.Start(ctx)
	}
	worker := operations.NewWorker(db, operations.AgentExecutor{Agent: agentClient, Store: db}, cfg.OperationPoll, cfg.OperationLease)
	worker.Issuer = &operations.CertificateIssuer{Store: db, Agent: agentClient, Auth: authService}
	worker.TempMigrate = &operations.TempCertificateMigrator{Store: db, Agent: agentClient, Auth: authService}
	worker.Lifecycle = &operations.LifecycleExecutor{Store: db, Agent: agentClient, Auth: authService}
	worker.PolicyApply = &operations.PolicyApplyExecutor{Store: db, Agent: agentClient}
	worker.ServerConfigApply = &operations.ServerConfigApplyExecutor{Store: db, Agent: agentClient}
	worker.ServerConfigRollback = &operations.ServerConfigRollbackExecutor{Store: db, Agent: agentClient}
	worker.NetworkApply = &operations.NetworkApplyExecutor{Store: db, Agent: agentClient}
	worker.NetworkNatApply = &operations.NetworkNatApplyExecutor{Store: db, HostNAT: hostnat.New(cfg.DockerSocket)}
	// A virtual-subnet change re-applies host NAT against the new subnet
	// source (and removes the stale route for the old one) through the same
	// executor the network management page uses.
	worker.ServerConfigApply.NAT = worker.NetworkNatApply
	worker.ServerConfigRollback.NAT = worker.NetworkNatApply
	worker.BackupRestore = &operations.BackupRestoreExecutor{Store: db, Agent: agentClient, Config: cfg}
	worker.ServiceRestart = &operations.ServiceRestartExecutor{Store: db, Agent: agentClient}
	go worker.Run(ctx)
	collector := &operations.Collector{Store: db, Agent: agentClient, Interval: 15 * time.Second}
	alerter := &operations.Alerter{Store: db, Interval: 60 * time.Second}
	trafficAlerter := &operations.TrafficAlerter{Store: db, Interval: 60 * time.Second}
	expiryWorker := &operations.ExpiryWorker{Store: db, Agent: agentClient, Interval: time.Minute}
	retentionWorker := &operations.RetentionWorker{Store: db, Interval: time.Hour, BackupPath: cfg.BackupPath}
	endpointMonitor := &operations.EndpointMonitor{Store: db, ResolveEndpoint: apiServer.ResolveClientEndpoint}
	go func() {
		if err := leadership.Elect(ctx, db.DB, "api-housekeeping", func(runCtx context.Context) {
			go collector.Run(runCtx)
			go alerter.Run(runCtx)
			go trafficAlerter.Run(runCtx)
			go expiryWorker.Run(runCtx)
			go endpointMonitor.Run(runCtx)
			retentionWorker.Run(runCtx)
		}); err != nil && ctx.Err() == nil {
			log.Printf("housekeeping leadership stopped: %v", err)
		}
	}()
	server := &http.Server{Addr: cfg.APIListen, Handler: apiServer.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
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
