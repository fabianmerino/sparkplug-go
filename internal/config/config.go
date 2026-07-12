package config

import (
	"fmt"
	"os"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/spf13/viper"
)

// Config struct holds all the configuration for the application
type Config struct {
	Server    ServerConfig    `mapstructure:"server"`
	MQTT      MQTTConfig      `mapstructure:"mqtt"`
	Storage   StorageConfig   `mapstructure:"storage"`
	Sparkplug SparkplugConfig `mapstructure:"sparkplug"`
	EdgeNode  EdgeNodeConfig  `mapstructure:"edge_node"`
}

// ServerConfig holds the configuration for the HTTP server
type ServerConfig struct {
	Port int `mapstructure:"port"`
}

// MQTTConfig holds the configuration for the MQTT client
type MQTTConfig struct {
	BrokerURL string `mapstructure:"broker_url"`
	ClientID  string `mapstructure:"client_id"`
	Username  string `mapstructure:"username"`
	Password  string `mapstructure:"password"`
	QoS       byte   `mapstructure:"qos"`
}

// StorageConfig holds the configuration for the storage
type StorageConfig struct {
	Type           string        `mapstructure:"type"`
	Path           string        `mapstructure:"path"`
	StaleThreshold time.Duration `mapstructure:"stale_threshold"`
}

// SparkplugConfig holds specific Sparkplug configuration
type SparkplugConfig struct {
	GroupID    string `mapstructure:"group_id"`
	EdgeNodeID string `mapstructure:"edge_node_id"`
	HostAppID  string `mapstructure:"host_app_id"`
	// AutoDiscoverable enables Sparkplug B automatic discovery via rebirth
	AutoDiscoverable bool `mapstructure:"auto-discoverable"`
}

// EdgeNodeConfig holds configuration for Edge Node operation
type EdgeNodeConfig struct {
	Enabled      bool               `mapstructure:"enabled" validate:"required"`
	HotReload    bool               `mapstructure:"hot_reload"`
	Drivers      []DriverEntry      `mapstructure:"drivers" validate:"dive"`
	StoreForward StoreForwardConfig `mapstructure:"store_forward"`
}

// StoreForwardConfig holds the Edge Node store & forward buffer settings.
// When enabled, DDATA publications that cannot reach the broker are queued
// on disk and replayed in order after reconnection.
type StoreForwardConfig struct {
	Enabled       bool          `mapstructure:"enabled"`
	Path          string        `mapstructure:"path"`
	MaxMessages   int           `mapstructure:"max_messages"`
	FlushInterval time.Duration `mapstructure:"flush_interval"`
}

// DriverEntry represents a driver configuration entry
type DriverEntry struct {
	Type       string `mapstructure:"type" validate:"required,oneof=modbus opcua opcda dnp3 s7 ethernetip"`
	ConfigFile string `mapstructure:"config_file" validate:"required"`
}

// LoadConfig loads the application configuration from a file and environment variables
func LoadConfig() (*Config, error) {
	// Set defaults
	setDefaults()

	// Attempt to read config file
	viper.SetConfigName("config")
	viper.SetConfigType("yaml")
	viper.AddConfigPath(".")
	viper.AddConfigPath("./config")
	viper.AddConfigPath("/etc/sparkplug-host-app")

	// Read from environment variables
	viper.AutomaticEnv()
	viper.SetEnvPrefix("SPARKPLUG")

	// Environment variable mappings
	viper.BindEnv("server.port", "SPARKPLUG_SERVER_PORT")
	viper.BindEnv("mqtt.broker_url", "SPARKPLUG_MQTT_BROKER_URL")
	viper.BindEnv("mqtt.client_id", "SPARKPLUG_MQTT_CLIENT_ID")
	viper.BindEnv("mqtt.username", "SPARKPLUG_MQTT_USERNAME")
	viper.BindEnv("mqtt.password", "SPARKPLUG_MQTT_PASSWORD")
	viper.BindEnv("mqtt.qos", "SPARKPLUG_MQTT_QOS")
	viper.BindEnv("storage.type", "SPARKPLUG_STORAGE_TYPE")
	viper.BindEnv("storage.path", "SPARKPLUG_STORAGE_PATH")
	viper.BindEnv("storage.stale_threshold", "SPARKPLUG_STORAGE_STALE_THRESHOLD")
	viper.BindEnv("sparkplug.group_id", "SPARKPLUG_GROUP_ID")
	viper.BindEnv("sparkplug.edge_node_id", "SPARKPLUG_EDGE_NODE_ID")
	viper.BindEnv("sparkplug.host_app_id", "SPARKPLUG_HOST_APP_ID") // <-- Add binding
	viper.BindEnv("sparkplug.auto-discoverable", "SPARKPLUG_AUTO_DISCOVERABLE")
	viper.BindEnv("edge_node.store_forward.enabled", "SPARKPLUG_STORE_FORWARD_ENABLED")
	viper.BindEnv("edge_node.store_forward.path", "SPARKPLUG_STORE_FORWARD_PATH")
	viper.BindEnv("edge_node.store_forward.max_messages", "SPARKPLUG_STORE_FORWARD_MAX_MESSAGES")

	// Read configuration file
	if err := viper.ReadInConfig(); err != nil {
		if _, ok := err.(viper.ConfigFileNotFoundError); ok {
			// Config file not found; generate a default one and inform the user.
			fmt.Println("No configuration file found. Generating default config/config.yaml.")
			if genErr := generateDefaultConfigFile(); genErr != nil {
				// Log or return an error if generation fails, but proceed with defaults/env vars.
				fmt.Printf("Warning: Error generating default config file: %v\n", genErr)
			}
			// Viper will proceed using defaults and environment variables since no file was read.
		} else {
			// Different error reading the config file (e.g., parsing error)
			return nil, fmt.Errorf("error reading config file: %w", err)
		}
	} else {
		fmt.Println("Using config file:", viper.ConfigFileUsed())
	}

	// Unmarshal configuration
	config := &Config{}
	if err := viper.Unmarshal(config); err != nil {
		return nil, fmt.Errorf("unable to decode into struct: %w", err)
	}

	// Validate configuration
	validate := validator.New()
	if err := validate.Struct(config); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return config, nil
}

// setDefaults sets the default values for the configuration
func setDefaults() {
	// Server defaults
	viper.SetDefault("server.port", 8080)

	// MQTT defaults
	viper.SetDefault("mqtt.broker_url", "tcp://localhost:1883")
	viper.SetDefault("mqtt.client_id", "sparkplug-host-app")
	viper.SetDefault("mqtt.qos", 1)

	// Storage defaults
	viper.SetDefault("storage.type", "bbolt")
	viper.SetDefault("storage.path", "data/sparkplug.db")
	viper.SetDefault("storage.stale_threshold", "5m") // 5 minutes

	// Sparkplug defaults
	viper.SetDefault("sparkplug.group_id", "SparkplugGroup")
	viper.SetDefault("sparkplug.edge_node_id", "PrimaryHost")
	viper.SetDefault("sparkplug.host_app_id", "sparkplug-host-app-instance-1") // <-- Add default
	viper.SetDefault("sparkplug.auto-discoverable", false)

	// Edge Node defaults
	viper.SetDefault("edge_node.enabled", false)
	viper.SetDefault("edge_node.hot_reload", false)

	// Store & forward defaults
	viper.SetDefault("edge_node.store_forward.enabled", false)
	viper.SetDefault("edge_node.store_forward.path", "data/edge_buffer.db")
	viper.SetDefault("edge_node.store_forward.max_messages", 100000)
	viper.SetDefault("edge_node.store_forward.flush_interval", "5s")
}

// generateDefaultConfigFile creates a default configuration file
func generateDefaultConfigFile() error {
	defaultConfig := `# Sparkplug Host Application Configuration

server:
  port: 8080

mqtt:
  broker_url: tcp://localhost:1883
  client_id: sparkplug-host-app # This is the MQTT client ID, distinct from HostAppID
  username: ""
  password: ""
  qos: 1

storage:
  type: bbolt
  path: data/sparkplug.db
  stale_threshold: 5m

sparkplug:
  group_id: SparkplugGroup
  edge_node_id: PrimaryHost # ID for this host when acting as an EoN node
  host_app_id: sparkplug-host-app-instance-1 # Unique ID for this host application instance
  auto-discoverable: false # Enable Sparkplug-B automatic node discovery via rebirth
`

	// Create the config directory if it doesn't exist
	if err := os.MkdirAll("config", 0755); err != nil {
		return err
	}

	// Write the default configuration file
	return os.WriteFile("config/config.yaml", []byte(defaultConfig), 0644)
}
