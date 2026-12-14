package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/core/config"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	resthandler "github.com/fabianmerino/sparkplug-go/host/adapters/primary/rest/gin"
	"github.com/fabianmerino/sparkplug-go/host/adapters/primary/web"
	"github.com/fabianmerino/sparkplug-go/host/adapters/primary/websocket"
	"github.com/fabianmerino/sparkplug-go/host/adapters/secondary/consolestore"
	"github.com/fabianmerino/sparkplug-go/host/adapters/secondary/historystore"
	"github.com/fabianmerino/sparkplug-go/host/adapters/secondary/timescalestore"
	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/fabianmerino/sparkplug-go/host/application"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	hostconfig "github.com/fabianmerino/sparkplug-go/host/config"
	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/gin-gonic/gin"
)

// consoleStores opens the user/session/audit stores for the configured
// storage type.
func consoleStores(cfg *config.ConfigBase, hc *hostconfig.Config) (auth.Store, audit.Store, alarms.Store, func(), error) {
	if cfg.Storage.Type == "memory" {
		return auth.NewMemoryStore(), audit.NewMemoryStore(hc.Console.AuditMaxLen), alarms.NewMemoryStore(), func() {}, nil
	}
	s, err := consolestore.Open(hc.Console.Path, hc.Console.AuditMaxLen)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return s, s, s, func() { _ = s.Close() }, nil
}

// historyStore opens the configured history backend and describes it for
// the log.
func historyStore(cfg *config.ConfigBase, hc *hostconfig.Config) (history.Store, string, error) {
	h := hc.History
	if h.Backend == "timescale" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s, err := timescalestore.Open(ctx, h.URL, timescalestore.Options{CompressAfter: h.CompressAfter})
		if err != nil {
			return nil, "", err
		}
		kind := "PostgreSQL"
		if s.Hypertable() {
			kind = "TimescaleDB hypertable"
		}
		return s, kind, nil
	}
	if cfg.Storage.Type == "memory" {
		return history.NewMemoryStore(), "memory", nil
	}
	s, err := historystore.Open(h.Path)
	return s, "bbolt " + h.Path, err
}

func serve() error {
	cfg, err := config.LoadConfig()
	if err != nil {
		return fmt.Errorf("load configuration: %w", err)
	}
	hc, err := hostconfig.Load(cfg)
	if err != nil {
		return fmt.Errorf("load host configuration: %w", err)
	}
	startedAt := time.Now()

	nodeRepo, deviceRepo, metricRepo, err := storage.NewRepositoryFactory(cfg).CreateRepositories()
	if err != nil {
		return fmt.Errorf("create repositories: %w", err)
	}

	// Users, sessions and audit.
	authStore, auditStore, alarmStore, closeConsole, err := consoleStores(cfg, hc)
	if err != nil {
		return err
	}
	defer closeConsole()
	var authSvc *auth.Service
	if hc.Auth.Enabled {
		authSvc = auth.NewService(authStore, auth.Options{SessionTTL: hc.Auth.SessionTTL})
		if err := bootstrapAdmin(authSvc, hc.Auth); err != nil {
			return err
		}
	} else {
		log.Println("WARNING: authentication is disabled (auth.enabled=false): anyone reaching the port is an admin")
	}

	// Real-time updates, optionally recorded into the history.
	wsHandler := websocket.NewWebSocketHandler(websocket.Options{
		Authenticate:   wsAuthenticator(authSvc),
		AllowedOrigins: hc.Web.AllowedOrigins,
	})
	var publisher ports.MetricsPublisher = websocket.NewMetricsPublisher(wsHandler)
	var recorder *history.Recorder
	if hc.History.Enabled {
		hs, desc, err := historyStore(cfg, hc)
		if err != nil {
			return err
		}
		defer hs.Close()
		recorder = history.NewRecorder(hs, history.RecorderOptions{Retention: hc.History.Retention})
		recorder.Start()
		defer recorder.Stop()
		publisher = history.NewPublisher(publisher, recorder)
		log.Printf("History enabled: %s, retention %s", desc, hc.History.Retention)
	}

	// Alarms evaluate every metric update; a new rule is checked against the
	// current values right away.
	var alarmEngine *alarms.Engine
	if hc.Alarms.Enabled {
		alarmEngine, err = alarms.NewEngine(alarmStore, alarms.Options{
			Audit:      auditStore,
			MaxHistory: hc.Alarms.MaxHistory,
			Snapshot: func() []*domain.Metric {
				ms, _ := metricRepo.FindAll()
				return ms
			},
		})
		if err != nil {
			return fmt.Errorf("start alarm engine: %w", err)
		}
		publisher = alarms.NewPublisher(publisher, alarmEngine)
		log.Println("Alarm engine enabled")
	}

	sparkplugClient, err := mqtt.NewSparkplugClient(
		cfg.MQTT.BrokerURL, cfg.MQTT.ClientID, cfg.MQTT.Username, cfg.MQTT.Password,
		cfg.Sparkplug.GroupID, cfg.Sparkplug.EdgeNodeID, cfg.Sparkplug.HostAppID,
		nodeRepo, deviceRepo, metricRepo, publisher, cfg.Sparkplug.AutoDiscoverable,
	)
	if err != nil {
		return fmt.Errorf("create Sparkplug client: %w", err)
	}

	appService := application.NewApplicationService(nodeRepo, deviceRepo, metricRepo, sparkplugClient)
	commands := application.NewCommandService(appService, sparkplugClient, auditStore, hc.Commands.RequireWritable)

	wsHandler.SetCommands(commands)

	restOpts := resthandler.Options{
		Commands:        commands,
		Auth:            authSvc,
		Audit:           auditStore,
		SecureCookie:    hc.Auth.SecureCookie,
		ConfigServerURL: hc.ConfigServer.URL,
		Info:            resthandler.InfoDTO{Title: hc.Web.Title, Version: version},
		Host: func() resthandler.HostDTO {
			return resthandler.HostDTO{
				HostAppID:     cfg.Sparkplug.HostAppID,
				BrokerURL:     cfg.MQTT.BrokerURL,
				MQTTConnected: sparkplugClient.IsOnline(),
				StartedAt:     startedAt,
				UptimeSeconds: int64(time.Since(startedAt).Seconds()),
				StorageType:   cfg.Storage.Type,
			}
		},
	}
	if recorder != nil {
		restOpts.History = recorder
	}
	if alarmEngine != nil {
		restOpts.Alarms = alarmEngine
	}
	restHandler := resthandler.NewHandler(appService, restOpts)
	rebirthManager := mqtt.NewRebirthManager(sparkplugClient)

	if os.Getenv("GIN_MODE") == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	router.Use(gin.Recovery(), requestLogger(), web.SecurityHeaders())
	_ = router.SetTrustedProxies(nil)
	restHandler.SetupRoutes(router)
	wsHandler.SetupRoutes(router)
	if hc.Web.Enabled {
		if web.Available() {
			web.SetupRoutes(router, web.Options{Title: hc.Web.Title})
			log.Println("Web console enabled at /")
		} else {
			log.Println("Web console not embedded in this build (built with -tags noweb or without web/dist)")
		}
	}

	log.Printf("Connecting to MQTT broker at %s...", cfg.MQTT.BrokerURL)
	if err := sparkplugClient.Connect(); err != nil {
		return fmt.Errorf("connect to MQTT broker: %w", err)
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Server.Port),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		log.Printf("Starting HTTP server on port %d...", cfg.Server.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Discovery runs once MQTT is up; the HTTP API is available meanwhile.
	go func() {
		<-sparkplugClient.Connected()
		log.Println("MQTT connection established")
		if cfg.Sparkplug.AutoDiscoverable {
			log.Println("Requesting rebirth for all known nodes...")
			if err := rebirthManager.RequestRebirthForAllNodes(); err != nil {
				log.Printf("Warning: Failed to request rebirth for all nodes: %v", err)
			}
		} else {
			log.Println("Auto-discovery disabled: skipping initial rebirth")
		}
		rebirthManager.StartRebirthScheduler(5 * time.Minute)
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}
	if err := sparkplugClient.Disconnect(); err != nil {
		log.Printf("Error disconnecting Sparkplug client: %v", err)
	}
	log.Println("Server exiting")
	return nil
}

// bootstrapAdmin creates the first admin from the configuration, or warns
// that nobody can log in yet.
func bootstrapAdmin(svc *auth.Service, ac hostconfig.AuthConfig) error {
	has, err := svc.HasUsers()
	if err != nil || has {
		return err
	}
	if ac.AdminPassword == "" {
		log.Println("WARNING: no users exist. Create the first admin with " +
			"`sparkplug-host user add <name> --role admin` or set auth.admin_password " +
			"(SPARKPLUG_AUTH_ADMIN_PASSWORD) and restart.")
		return nil
	}
	created, err := svc.Bootstrap(ac.AdminUsername, ac.AdminPassword)
	if err != nil {
		return err
	}
	if created {
		log.Printf("Created admin user %q from the configuration; change its password and remove auth.admin_password", ac.AdminUsername)
	}
	return nil
}

func wsAuthenticator(svc *auth.Service) websocket.Authenticator {
	return func(r *http.Request) (websocket.Principal, error) {
		p, err := resthandler.Resolve(svc, r)
		if err != nil {
			return websocket.Principal{}, err
		}
		return websocket.Principal{Username: p.Username, Role: p.Role}, nil
	}
}

// requestLogger logs requests (never credentials or cookies), skipping the
// health probe.
func requestLogger() gin.HandlerFunc {
	return gin.LoggerWithConfig(gin.LoggerConfig{SkipPaths: []string{"/health"}})
}
