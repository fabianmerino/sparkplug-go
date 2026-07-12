//go:build windows
// +build windows

package opcda

import (
	"fmt"
	"os"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"gopkg.in/yaml.v3"
)

// OPCDAFileConfig represents the OPC-DA configuration file structure
type OPCDAFileConfig struct {
	Server OPCDAServer  `yaml:"server"`
	Groups []OPCDAGroup `yaml:"groups"`
}

// OPCDAServer represents the OPC-DA server configuration
type OPCDAServer struct {
	Host       string `yaml:"host"`
	ProgID     string `yaml:"prog_id"`
	UpdateRate int32  `yaml:"update_rate"` // milliseconds
}

// OPCDAGroup represents an OPC-DA group configuration
type OPCDAGroup struct {
	Name       string     `yaml:"name"`
	ID         string     `yaml:"id"`
	UpdateRate int32      `yaml:"update_rate"` // milliseconds (overrides server default)
	DeadBand   float32    `yaml:"dead_band"`   // percentage (0.0-100.0)
	Tags       []OPCDATag `yaml:"tags"`
}

// OPCDATag represents an OPC-DA tag configuration
type OPCDATag struct {
	Name        string `yaml:"name"`
	Address     string `yaml:"address"`   // OPC item ID
	DataType    string `yaml:"data_type"` // boolean, int8, int16, int32, uint8, uint16, uint32, float32, float64, string, datetime
	Description string `yaml:"description"`
	Writable    bool   `yaml:"writable"` // Can this tag be written to?
}

// LoadOPCDAConfig loads the OPC-DA configuration from a YAML file
func LoadOPCDAConfig(configPath string) (*OPCDAFileConfig, []ports.DeviceInfo, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config OPCDAFileConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, nil, fmt.Errorf("failed to parse config: %w", err)
	}

	// Validate configuration
	if err := validateConfig(&config); err != nil {
		return nil, nil, fmt.Errorf("config validation failed: %w", err)
	}

	// Build device info for each group
	devices := make([]ports.DeviceInfo, 0, len(config.Groups))
	for _, group := range config.Groups {
		deviceInfo := ports.DeviceInfo{
			ID:     group.ID,
			Name:   group.Name,
			Type:   "opcda",
			Status: "online",
		}
		devices = append(devices, deviceInfo)
	}

	return &config, devices, nil
}

// validateConfig validates the OPC-DA configuration
func validateConfig(config *OPCDAFileConfig) error {
	if config.Server.Host == "" {
		return fmt.Errorf("server host is required")
	}
	if config.Server.ProgID == "" {
		return fmt.Errorf("server prog_id is required")
	}
	if config.Server.UpdateRate <= 0 {
		config.Server.UpdateRate = 1000 // Default 1 second
	}

	if len(config.Groups) == 0 {
		return fmt.Errorf("at least one group is required")
	}

	// Validate groups
	groupIDs := make(map[string]bool)
	for i, group := range config.Groups {
		if group.Name == "" {
			return fmt.Errorf("group[%d]: name is required", i)
		}
		if group.ID == "" {
			return fmt.Errorf("group[%d]: id is required", i)
		}
		if groupIDs[group.ID] {
			return fmt.Errorf("duplicate group ID: %s", group.ID)
		}
		groupIDs[group.ID] = true

		// Use server default if not specified
		if group.UpdateRate <= 0 {
			config.Groups[i].UpdateRate = config.Server.UpdateRate
		}

		// Validate tags
		if len(group.Tags) == 0 {
			return fmt.Errorf("group %s: at least one tag is required", group.Name)
		}

		tagNames := make(map[string]bool)
		for j, tag := range group.Tags {
			if tag.Name == "" {
				return fmt.Errorf("group %s, tag[%d]: name is required", group.Name, j)
			}
			if tag.Address == "" {
				return fmt.Errorf("group %s, tag[%d]: address is required", group.Name, j)
			}
			if tagNames[tag.Name] {
				return fmt.Errorf("group %s: duplicate tag name: %s", group.Name, tag.Name)
			}
			tagNames[tag.Name] = true

			// Validate data type
			validTypes := map[string]bool{
				"boolean": true, "int8": true, "int16": true, "int32": true,
				"uint8": true, "uint16": true, "uint32": true,
				"float32": true, "float64": true, "string": true, "datetime": true,
			}
			if tag.DataType != "" && !validTypes[tag.DataType] {
				return fmt.Errorf("group %s, tag %s: invalid data type: %s", group.Name, tag.Name, tag.DataType)
			}
		}
	}

	return nil
}
