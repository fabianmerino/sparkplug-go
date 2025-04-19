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

	"github.com/fabianmerino/sparkplug-host-app/internal/adapters/primary/rest"
	"github.com/fabianmerino/sparkplug-host-app/internal/adapters/primary/websocket"
	"github.com/fabianmerino/sparkplug-host-app/internal/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-host-app/internal/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-host-app/internal/config"
	"github.com/fabianmerino/sparkplug-host-app/internal/core/services"
	"github.com/gin-gonic/gin"
)

func main() {
	// Load configuration
	cfg, err := config.LoadConfig()
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	// Create repositories
	repositoryFactory := storage.NewRepositoryFactory(cfg)
	nodeRepo, deviceRepo, metricRepo, err := repositoryFactory.CreateRepositories()
	if err != nil {
		log.Fatalf("Failed to create repositories: %v", err)
	}

	// Create WebSocket handler and metrics publisher
	wsHandler := websocket.NewWebSocketHandler()
	metricsPublisher := websocket.NewMetricsPublisher(wsHandler)

	// Create Sparkplug client
	sparkplugClient, err := mqtt.NewSparkplugClient(
		cfg.MQTT.BrokerURL,
		cfg.MQTT.ClientID,
		cfg.MQTT.Username,
		cfg.MQTT.Password,
		cfg.Sparkplug.GroupID,
		cfg.Sparkplug.EdgeNodeID,
		cfg.Sparkplug.HostAppID,
		nodeRepo,
		deviceRepo,
		metricRepo,
		metricsPublisher,
		cfg.Sparkplug.AutoDiscoverable,
	)
	if err != nil {
		log.Fatalf("Failed to create Sparkplug client: %v", err)
	}

	// Create ApplicationService
	appService := services.NewApplicationService(
		nodeRepo,
		deviceRepo,
		metricRepo,
		sparkplugClient,
	)

	// Create REST API handler using ApplicationService
	restHandler := rest.NewHandler(appService)

	// Create rebirth manager
	rebirthManager := mqtt.NewRebirthManager(sparkplugClient)

	// Setup HTTP server with Gin
	router := gin.Default()

	// Setup routes
	restHandler.SetupRoutes(router)
	wsHandler.SetupRoutes(router, sparkplugClient)

	// Connect to MQTT broker
	log.Printf("Connecting to MQTT broker at %s...", cfg.MQTT.BrokerURL)
	err = sparkplugClient.Connect()
	if err != nil {
		log.Fatalf("Failed to connect to MQTT broker: %v", err)
	}

	// Wait for MQTT connection before rebirth
	log.Println("Esperando a que MQTT se conecte...")
	<-sparkplugClient.Connected()
	log.Println("Conexión MQTT establecida, solicitando rebirth...")

	// Initial discovery: request rebirth only if auto-discovery enabled
	if cfg.Sparkplug.AutoDiscoverable {
		log.Println("Requesting rebirth for all known nodes...")
		err = rebirthManager.RequestRebirthForAllNodes()
		if err != nil {
			log.Printf("Warning: Failed to request rebirth for all nodes: %v", err)
		}
	} else {
		log.Println("Auto-discovery disabled: skipping initial rebirth")
	}

	// Start rebirth scheduler
	rebirthInterval := 5 * time.Minute
	rebirthManager.StartRebirthScheduler(rebirthInterval)

	// Start HTTP server
	srv := &http.Server{
		Addr:    fmt.Sprintf(":%d", cfg.Server.Port),
		Handler: router,
	}

	// Start HTTP server in a goroutine
	go func() {
		log.Printf("Starting HTTP server on port %d...", cfg.Server.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server error: %v", err)
		}
	}()

	// Wait for interrupt signal to gracefully shutdown the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down...")

	// Graceful HTTP server shutdown
	ctxShut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctxShut); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	} else {
		log.Println("HTTP server gracefully stopped")
	}

	// Disconnect Sparkplug client
	if err := sparkplugClient.Disconnect(); err != nil {
		log.Printf("Error disconnecting Sparkplug client: %v", err)
	} else {
		log.Println("Sparkplug client disconnected")
	}

	log.Println("Server exiting")
}
