package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/dnp3"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/modbus"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/opcda"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/opcua"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/s7"
	"github.com/fabianmerino/sparkplug-go/edge/application/lifecycle"
	"github.com/fabianmerino/sparkplug-go/edge/application/session"
	"github.com/fabianmerino/sparkplug-go/edge/application/storeforward"
	"github.com/fabianmerino/sparkplug-go/edge/config"
)

// statusInterval is how often driver health is checked (and drivers that
// failed to start are retried).
const statusInterval = 10 * time.Second

func main() {
	cfg, err := config.LoadEdgeNodeConfig()
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}
	if !cfg.EdgeNode.Enabled {
		log.Println("Edge Node functionality is disabled in configuration. Set edge_node.enabled: true to enable.")
		return
	}
	log.Printf("Starting Edge Node %s/%s", cfg.Sparkplug.GroupID, cfg.Sparkplug.EdgeNodeID)

	// Drivers: created (configuration validated) but not connected yet.
	factory := drivers.NewDriverFactory()
	factory.Register("modbus", modbus.NewModbusDriver)
	factory.Register("opcua", opcua.NewOPCUADriver)
	factory.Register("opcda", opcda.NewOPCDADriver)
	factory.Register("dnp3", dnp3.NewDNP3Driver)
	factory.Register("s7", s7.NewS7Driver)

	driverInstances, err := factory.CreateFromConfig(cfg.EdgeNode.Drivers)
	if err != nil {
		log.Fatalf("Failed to create drivers: %v", err)
	}
	entries := make([]lifecycle.Entry, len(driverInstances))
	for i, d := range driverInstances {
		entries[i] = lifecycle.Entry{ConfigPath: cfg.EdgeNode.Drivers[i].ConfigFile, Driver: d}
	}

	// Sparkplug session on top of the MQTT client: it owns bdSeq/seq, the
	// NBIRTH/DBIRTH sequence (on every connect and on rebirth requests) and
	// routes DCMD writes to the drivers.
	client, err := mqtt.NewEdgeNodeClient(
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
	sess := session.New(client, session.Options{})

	manager := lifecycle.New(sess, entries)
	remoteMode, err := lifecycle.ParseRemoteMode(cfg.EdgeNode.RemoteConfig)
	if err != nil {
		log.Fatalf("Invalid configuration: %v", err)
	}
	manager.SetRemoteMode(remoteMode)
	if remoteMode != lifecycle.RemoteOff {
		log.Printf("Remote driver configuration: %s", remoteMode)
	}
	// NCMD Drivers/<name>/Config replaces a driver file (remote_config: write).
	client.RegisterMetricHandler(func(_, _, name string, _ domain.MetricDataType, value any) error {
		if handled, err := manager.HandleNodeCommand(name, value); handled {
			return err
		}
		return nil
	})
	if err := manager.Apply(); err != nil {
		log.Fatalf("Invalid device inventory: %v", err)
	}

	// Data path: driver -> (store & forward) -> session -> MQTT.
	var publish func(deviceID string, metrics []ports.MetricPayload) error
	var sf *storeforward.Service
	if cfg.EdgeNode.StoreForward.Enabled {
		buffer, err := storage.NewBBoltMetricBuffer(cfg.EdgeNode.StoreForward.Path, cfg.EdgeNode.StoreForward.MaxMessages)
		if err != nil {
			log.Fatalf("Failed to open store & forward buffer: %v", err)
		}
		defer buffer.Close()
		sf = storeforward.New(sess, buffer, cfg.EdgeNode.StoreForward.FlushInterval, session.IsPermanent)
		sess.OnReady(sf.TriggerFlush)
		publish = sf.PublishDeviceData
		log.Printf("Store & forward enabled (buffer: %s, max %d messages, %d pending)",
			cfg.EdgeNode.StoreForward.Path, cfg.EdgeNode.StoreForward.MaxMessages, sf.Pending())
	} else {
		publish = func(deviceID string, metrics []ports.MetricPayload) error {
			err := sess.PublishDeviceData(deviceID, metrics)
			if errors.Is(err, session.ErrNotReady) {
				return nil // offline without store & forward: data is dropped
			}
			return err
		}
	}
	for _, d := range driverInstances {
		d.RegisterDataHandler(publish)
	}

	sess.Start()
	log.Printf("Connecting to MQTT broker at %s...", cfg.MQTT.BrokerURL)
	if err := client.Connect(); err != nil {
		log.Fatalf("Failed to connect to MQTT broker: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager.Start(ctx)

	var watcher *drivers.ConfigWatcher
	if cfg.EdgeNode.HotReload {
		watcher, err = drivers.NewConfigWatcher(manager.Reload, 0)
		if err != nil {
			log.Fatalf("Failed to create config watcher: %v", err)
		}
		for _, e := range entries {
			if err := watcher.Watch(e.ConfigPath); err != nil {
				log.Printf("Warning: hot reload disabled for %s: %v", e.ConfigPath, err)
			}
		}
		watcher.Start()
		log.Println("Hot reload enabled")
	}

	go func() {
		ticker := time.NewTicker(statusInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := manager.RefreshStatus(ctx); err != nil {
					log.Printf("Driver status: %v", err)
				}
			}
		}
	}()

	log.Println("Edge Node is running. Press Ctrl+C to exit.")
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutting down Edge Node...")

	// Order: no more reloads, no more data, then flush state and leave the
	// broker with a graceful NDEATH.
	if watcher != nil {
		_ = watcher.Stop()
	}
	cancel()
	manager.Stop()
	if sf != nil {
		sf.Stop()
	}
	sess.Stop()
	if err := client.Disconnect(); err != nil {
		log.Printf("Error disconnecting: %v", err)
	}
	log.Println("Edge Node shutdown complete")
}
