package main

import (
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	restgofr "github.com/fabianmerino/sparkplug-go/config-server/internal/adapters/primary/rest/gofr"
	"github.com/fabianmerino/sparkplug-go/config-server/internal/application"
	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/core/config"
	"gofr.dev/pkg/gofr"
	"gofr.dev/pkg/gofr/http/response"
)

func main() {
	// Create GoFr application
	app := gofr.New()

	// Load configuration
	cfg, err := config.LoadConfig()
	if err != nil {
		app.Logger().Fatalf("Failed to load configuration: %v", err)
	}

	// Create repository factory
	repositoryFactory := storage.NewRepositoryFactory(cfg)

	// Create configuration repository
	configRepo, err := repositoryFactory.CreateConfigRepository()
	if err != nil {
		app.Logger().Fatalf("Failed to create config repository: %v", err)
	}
	defer configRepo.Close()

	// Initialize default configuration settings
	if err := configRepo.InitializeDefaultSettings(); err != nil {
		app.Logger().Fatalf("Failed to initialize default settings: %v", err)
	}

	// Create configuration reloader
	configReloader := application.NewConfigReloader(cfg, nil)

	// Create configuration service
	configService := application.NewConfigService(configRepo, configReloader)
	configReloader.SetConfigService(configService)

	// Create REST handlers
	configHandler := restgofr.NewConfigHandler(configService)

	// Setup configuration routes
	configHandler.SetupConfigRoutes(app)

	// Setup admin dashboard route
	app.GET("/admin", func(ctx *gofr.Context) (interface{}, error) {
		return map[string]interface{}{
			"message": "Sparkplug Host Admin Dashboard",
			"version": "1.0.0",
			"config_api": map[string]string{
				"settings": "/api/config/settings",
				"export":   "/api/config/export",
				"import":   "/api/config/import",
			},
			"documentation": "https://github.com/fabianmerino/sparkplug-go",
		}, nil
	})

	// Setup health check route
	app.GET("/health", func(ctx *gofr.Context) (interface{}, error) {
		version, err := configService.GetConfigVersion()
		if err != nil {
			return nil, err
		}

		return map[string]interface{}{
			"status":         "healthy",
			"config_version": version,
			"timestamp":      time.Now().Unix(),
		}, nil
	})

	// Setup metrics route
	app.GET("/metrics", func(ctx *gofr.Context) (interface{}, error) {
		settings, err := configService.GetAllConfigSettings()
		if err != nil {
			return nil, err
		}
		version, err := configService.GetConfigVersion()
		if err != nil {
			return nil, err
		}

		// Count settings by category
		categoryCounts := make(map[string]int)
		for _, setting := range settings {
			categoryCounts[string(setting.Category)]++
		}

		return map[string]interface{}{
			"total_settings": len(settings),
			"categories":     categoryCounts,
			"config_version": version,
			"timestamp":      time.Now().Unix(),
		}, nil
	})

	// Setup WebSocket route for real-time configuration updates
	app.WebSocket("/ws/config", func(ctx *gofr.Context) (interface{}, error) {
		var message map[string]interface{}

		err := ctx.Bind(&message)
		if err != nil {
			return nil, err
		}

		// Handle different WebSocket message types
		msgType, ok := message["type"].(string)
		if !ok {
			return nil, fmt.Errorf("invalid message type")
		}

		switch msgType {
		case "subscribe":
			// Handle subscription to configuration updates
			return map[string]interface{}{
				"type":    "subscribed",
				"message": "Subscribed to configuration updates",
			}, nil
		case "get_setting":
			// Handle request for specific setting
			key, ok := message["key"].(string)
			if !ok {
				return nil, fmt.Errorf("setting key required")
			}

			setting, err := configService.GetConfigSetting(key)
			if err != nil {
				return nil, err
			}

			return map[string]interface{}{
				"type":    "setting",
				"setting": setting,
			}, nil
		default:
			return nil, fmt.Errorf("unknown message type: %s", msgType)
		}
	})

	app.GET("/admin/dashboard", func(ctx *gofr.Context) (interface{}, error) {
		return response.File{Content: []byte(getAdminDashboardHTML()), ContentType: "text/html; charset=utf-8"}, nil
	})

	// Setup configuration initialization route
	app.POST("/api/config/init", func(ctx *gofr.Context) (interface{}, error) {
		if err := configService.InitializeDefaultSettings(); err != nil {
			return nil, fmt.Errorf("failed to initialize default settings: %v", err)
		}

		return map[string]string{"message": "Default configuration settings initialized"}, nil
	})

	// Setup graceful shutdown
	go func() {
		sigChan := make(chan os.Signal, 1)
		signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
		<-sigChan

		app.Logger().Info("Shutting down configuration server...")

		// Close configuration repository
		if err := configRepo.Close(); err != nil {
			app.Logger().Errorf("Error closing config repository: %v", err)
		}

		app.Logger().Info("Configuration server shutdown complete")
		os.Exit(0)
	}()

	// Start the server
	app.Logger().Infof("Starting Sparkplug Host Configuration Server on port %d", cfg.Server.Port)
	app.Run()
}

// getAdminDashboardHTML returns the HTML for the admin dashboard
func getAdminDashboardHTML() string {
	return `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>Sparkplug Host Config Dashboard</title>
  <style>
    body { font-family: Arial, sans-serif; margin: 24px; background: #f7f7f7; }
    .card { background: white; border-radius: 8px; padding: 16px; margin-bottom: 16px; box-shadow: 0 2px 6px rgba(0,0,0,.08); }
    button { padding: 8px 14px; margin-right: 8px; border: 0; border-radius: 4px; background: #1976d2; color: white; cursor: pointer; }
    pre { background: #111; color: #ddd; padding: 12px; border-radius: 6px; overflow: auto; }
    input { padding: 8px; margin-right: 8px; width: 320px; }
  </style>
</head>
<body>
  <div class="card">
    <h2>Sparkplug Host Configuration</h2>
    <p>Minimal MVP dashboard for config API testing.</p>
    <p><strong>Saved, not applied:</strong> changes made here are stored by the
    configuration server. The Primary Host and the Edge Node load their
    configuration (YAML and environment variables) when they start, so a
    saved value is not in effect in a running service.</p>
    <button onclick="loadSettings()">Load Settings</button>
    <button onclick="exportConfig()">Export</button>
  </div>

  <div class="card">
    <h3>Update One Key</h3>
    <input id="cfgKey" placeholder="mqtt.client_id">
    <input id="cfgValue" placeholder="new-value">
    <button onclick="updateOne()">Update</button>
  </div>

  <div class="card">
    <h3>Response</h3>
    <pre id="out">Ready</pre>
  </div>

  <script>
    function print(data) {
      document.getElementById('out').textContent = typeof data === 'string' ? data : JSON.stringify(data, null, 2);
    }

    async function loadSettings() {
      const r = await fetch('/api/config/settings');
      const j = await r.json();
      print(j);
    }

    async function exportConfig() {
      const r = await fetch('/api/config/export');
      const j = await r.json();
      print(j);
    }

    async function updateOne() {
      const key = document.getElementById('cfgKey').value;
      const raw = document.getElementById('cfgValue').value;
      if (!key) { print('Key required'); return; }
      let value = raw;
      if (raw === 'true') value = true;
      if (raw === 'false') value = false;
      if (!isNaN(Number(raw)) && raw.trim() !== '') value = Number(raw);
      const r = await fetch('/api/config/settings/' + encodeURIComponent(key), {
        method: 'PUT',
        headers: {'Content-Type':'application/json'},
        body: JSON.stringify({value: value})
      });
      const j = await r.json();
      print(j);
    }
  </script>
</body>
</html>`
}
