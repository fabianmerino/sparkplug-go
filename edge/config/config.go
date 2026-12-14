package config

import (
	"fmt"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/spf13/viper"

	coreconfig "github.com/fabianmerino/sparkplug-go/core/config"
)

// Config is the full configuration used by the Edge Node service: the shared
// base plus the Edge Node extension (drivers, store & forward).
type Config struct {
	coreconfig.ConfigBase `mapstructure:",squash"`
	EdgeNode              EdgeNodeConfig `mapstructure:"edge_node"`
}

// EdgeNodeConfig holds configuration for Edge Node operation
type EdgeNodeConfig struct {
	Enabled   bool `mapstructure:"enabled"`
	HotReload bool `mapstructure:"hot_reload"`
	// RemoteConfig publishes the driver files as node metrics so a Primary
	// Host can show them ("read") or also replace them by NCMD ("write").
	// Default "off": the files can hold credentials.
	RemoteConfig string             `mapstructure:"remote_config" validate:"omitempty,oneof=off read write"`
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

// LoadEdgeNodeConfig loads the shared configuration plus the Edge Node
// extension (drivers, store & forward), validating edge_node.drivers[].type.
// Use this for edge-node only.
func LoadEdgeNodeConfig() (*Config, error) {
	if err := coreconfig.ReadViperConfig(); err != nil {
		return nil, err
	}

	_ = viper.BindEnv("edge_node.remote_config", "SPARKPLUG_EDGE_NODE_REMOTE_CONFIG")

	full := &Config{}
	if err := viper.Unmarshal(full); err != nil {
		return nil, fmt.Errorf("unable to decode into struct: %w", err)
	}

	if err := validator.New().Struct(full); err != nil {
		return nil, fmt.Errorf("configuration validation failed: %w", err)
	}

	return full, nil
}
