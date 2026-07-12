package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/dnp3"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/drivers"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/modbus"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/opcda"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/opcua"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/repository"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/s7"
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/internal/application"
	"github.com/fabianmerino/sparkplug-go/internal/config"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

func main() {
	// Load configuration (shared base + Edge Node extension)
	cfg, err := config.LoadEdgeNodeConfig()
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	// Check if Edge Node is enabled
	if !cfg.EdgeNode.Enabled {
		log.Println("Edge Node functionality is disabled in configuration. Set edge_node.enabled: true to enable.")
		log.Println("Exiting...")
		return
	}

	log.Printf("Starting Edge Node with Group ID: %s, Node ID: %s", cfg.Sparkplug.GroupID, cfg.Sparkplug.EdgeNodeID)

	// Create in-memory repositories
	nodeRepo := repository.NewMemoryNodeRepository()
	deviceRepo := repository.NewMemoryDeviceRepository()
	metricRepo := repository.NewMemoryMetricRepository()

	// Create Edge Node MQTT client
	edgeNodeClient, err := mqtt.NewEdgeNodeClient(
		cfg.MQTT.BrokerURL,
		cfg.MQTT.ClientID+"-edge",
		cfg.MQTT.Username,
		cfg.MQTT.Password,
		cfg.Sparkplug.GroupID,
		cfg.Sparkplug.EdgeNodeID,
	)
	if err != nil {
		log.Fatalf("Error creating Edge Node client: %v", err)
	}

	// Create Edge Node service
	var edgeNodeService ports.EdgeNodeService = application.NewEdgeNodeService(
		edgeNodeClient,
		nodeRepo,
		deviceRepo,
		metricRepo,
	)

	// Wrap with store & forward buffering if enabled
	if cfg.EdgeNode.StoreForward.Enabled {
		buffer, err := storage.NewBBoltMetricBuffer(
			cfg.EdgeNode.StoreForward.Path,
			cfg.EdgeNode.StoreForward.MaxMessages,
		)
		if err != nil {
			log.Fatalf("Failed to open store & forward buffer: %v", err)
		}
		defer buffer.Close()

		edgeNodeService = application.NewStoreForwardService(
			edgeNodeService,
			buffer,
			cfg.EdgeNode.StoreForward.FlushInterval,
		)
		log.Printf("Store & forward enabled (buffer: %s, max %d messages)",
			cfg.EdgeNode.StoreForward.Path, cfg.EdgeNode.StoreForward.MaxMessages)
	}

	// Create driver factory and register driver types
	factory := drivers.NewDriverFactory()
	factory.Register("modbus", modbus.NewModbusDriver)
	factory.Register("opcua", opcua.NewOPCUADriver)
	factory.Register("opcda", opcda.NewOPCDADriver)
	factory.Register("dnp3", dnp3.NewDNP3Driver)
	factory.Register("s7", s7.NewS7Driver)
	// Future: factory.Register("ethernetip", ethernetip.NewEtherNetIPDriver)

	// Create drivers from configuration
	log.Printf("Initializing %d driver(s)...", len(cfg.EdgeNode.Drivers))
	driverInstances, err := factory.CreateFromConfig(cfg.EdgeNode.Drivers)
	if err != nil {
		log.Fatalf("Failed to create drivers: %v", err)
	}

	ctx := context.Background()

	// Initialize all drivers
	for _, driver := range driverInstances {
		log.Printf("Initializing driver: %s (%s)", driver.Name(), driver.Type())
		if err := driver.Init(ctx); err != nil {
			log.Fatalf("Failed to initialize driver %s: %v", driver.Name(), err)
		}

		// Register data handler to publish to Sparkplug
		driver.RegisterDataHandler(func(deviceID string, metrics []ports.MetricPayload) error {
			return edgeNodeService.PublishDeviceData(deviceID, metrics)
		})

		log.Printf("Driver %s initialized successfully", driver.Name())
	}

	// Setup hot-reload if enabled
	var configWatcher *drivers.ConfigWatcher
	if cfg.EdgeNode.HotReload {
		log.Println("Hot-reload is enabled. Watching configuration files...")
		configWatcher, err = drivers.NewConfigWatcher()
		if err != nil {
			log.Fatalf("Failed to create config watcher: %v", err)
		}

		// Register each driver's config file for watching
		for i, driverEntry := range cfg.EdgeNode.Drivers {
			if err := configWatcher.AddDriver(driverEntry.ConfigFile, driverInstances[i]); err != nil {
				log.Printf("Warning: Failed to watch config file %s: %v", driverEntry.ConfigFile, err)
			}
		}

		configWatcher.Start()
		defer configWatcher.Stop()
	}

	// Connect to MQTT broker
	log.Printf("Connecting to MQTT broker at %s...", cfg.MQTT.BrokerURL)
	if err := edgeNodeService.Connect(); err != nil {
		log.Fatalf("Failed to connect to MQTT broker: %v", err)
	}

	// Wait for MQTT connection to be ready
	<-edgeNodeClient.Connected()
	log.Println("Connected to MQTT broker")

	// Start all drivers
	log.Println("Starting drivers...")
	for _, driver := range driverInstances {
		if err := driver.Start(); err != nil {
			log.Fatalf("Failed to start driver %s: %v", driver.Name(), err)
		}
		log.Printf("Driver %s started", driver.Name())
	}

	log.Println("Edge Node is running. Press Ctrl+C to exit.")

	// Wait for interrupt signal to gracefully shut down
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down Edge Node...")

	// Stop all drivers
	for _, driver := range driverInstances {
		log.Printf("Stopping driver %s...", driver.Name())
		if err := driver.Stop(); err != nil {
			log.Printf("Error stopping driver %s: %v", driver.Name(), err)
		}
	}

	// Disconnect from MQTT broker
	log.Printf("Disconnecting from MQTT broker...")
	if err := edgeNodeService.Disconnect(); err != nil {
		log.Printf("Error disconnecting: %v", err)
	}

	log.Println("Edge Node shutdown complete")
}
