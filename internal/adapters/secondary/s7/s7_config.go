package s7

import (
	"fmt"
	"os"
	"strings"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"gopkg.in/yaml.v3"
)

// S7FileConfig represents the YAML configuration file structure
type S7FileConfig struct {
	S7 S7Config `yaml:"s7"`
}

// S7Config represents the root S7 configuration
type S7Config struct {
	PLC        S7PLC      `yaml:"plc"`
	DataBlocks []S7DB     `yaml:"data_blocks"`
	Inputs     []S7IO     `yaml:"inputs,omitempty"`
	Outputs    []S7IO     `yaml:"outputs,omitempty"`
	Markers    []S7Marker `yaml:"markers,omitempty"`
}

// S7PLC represents the PLC connection configuration
type S7PLC struct {
	Name         string `yaml:"name"`          // Device name for Sparkplug
	IP           string `yaml:"ip"`            // PLC IP address
	Rack         int    `yaml:"rack"`          // PLC rack number (usually 0)
	Slot         int    `yaml:"slot"`          // PLC slot number (usually 1 or 2)
	Type         string `yaml:"type"`          // PLC type: S7-200, S7-300, S7-400, S7-1200, S7-1500
	PollInterval int    `yaml:"poll_interval"` // Poll interval in milliseconds
}

// S7DB represents a Data Block (DB) configuration
type S7DB struct {
	Name        string `yaml:"name"`               // DB name for Sparkplug metric
	DBNumber    int    `yaml:"db_number"`          // DB number (e.g., 1 for DB1)
	Offset      int    `yaml:"offset"`             // Start byte offset in DB
	DataType    string `yaml:"data_type"`          // Data type: bool, int16, int32, uint16, uint32, float32, string
	Length      int    `yaml:"length,omitempty"`   // Length for string types
	Writable    bool   `yaml:"writable,omitempty"` // Whether the tag is writable
	Description string `yaml:"description,omitempty"`
}

// S7IO represents Input/Output (I/Q) configuration
type S7IO struct {
	Name        string `yaml:"name"`               // IO name for Sparkplug metric
	Address     string `yaml:"address"`            // Address (e.g., "I0.0", "Q1.2")
	DataType    string `yaml:"data_type"`          // Data type: bool, byte, int16, int32
	Writable    bool   `yaml:"writable,omitempty"` // Whether writable (outputs only)
	Description string `yaml:"description,omitempty"`
}

// S7Marker represents Marker (M) memory configuration
type S7Marker struct {
	Name        string `yaml:"name"`      // Marker name for Sparkplug metric
	Address     string `yaml:"address"`   // Address (e.g., "M0.0", "MW10")
	DataType    string `yaml:"data_type"` // Data type: bool, byte, int16, int32
	Writable    bool   `yaml:"writable,omitempty"`
	Description string `yaml:"description,omitempty"`
}

// LoadS7Config loads and validates the S7 configuration from a YAML file
func LoadS7Config(filePath string) (S7Config, []ports.DeviceInfo, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return S7Config{}, nil, fmt.Errorf("failed to read S7 config file: %w", err)
	}

	var fileConfig S7FileConfig
	if err := yaml.Unmarshal(data, &fileConfig); err != nil {
		return S7Config{}, nil, fmt.Errorf("failed to parse S7 config YAML: %w", err)
	}

	config := fileConfig.S7

	// Validate configuration
	if err := validateConfig(config); err != nil {
		return S7Config{}, nil, fmt.Errorf("S7 configuration validation failed: %w", err)
	}

	// Build device info list
	devices := buildDeviceInfoList(config)

	return config, devices, nil
}

// validateConfig validates the S7 configuration
func validateConfig(config S7Config) error {
	// Validate PLC configuration
	if config.PLC.Name == "" {
		return fmt.Errorf("PLC name is required")
	}
	if config.PLC.IP == "" {
		return fmt.Errorf("PLC IP address is required")
	}
	if config.PLC.Rack < 0 {
		return fmt.Errorf("PLC rack must be >= 0")
	}
	if config.PLC.Slot < 0 {
		return fmt.Errorf("PLC slot must be >= 0")
	}
	if config.PLC.Type == "" {
		return fmt.Errorf("PLC type is required (S7-200, S7-300, S7-400, S7-1200, S7-1500)")
	}
	if config.PLC.PollInterval <= 0 {
		config.PLC.PollInterval = 1000 // Default 1 second
	}

	// Validate data types
	validTypes := map[string]bool{
		"bool": true, "byte": true,
		"int16": true, "int32": true,
		"uint16": true, "uint32": true,
		"float32": true, "string": true,
	}

	// Validate DBs
	for i, db := range config.DataBlocks {
		if db.Name == "" {
			return fmt.Errorf("data block %d: name is required", i)
		}
		if db.DBNumber <= 0 {
			return fmt.Errorf("data block %s: db_number must be > 0", db.Name)
		}
		if db.Offset < 0 {
			return fmt.Errorf("data block %s: offset must be >= 0", db.Name)
		}
		if !validTypes[db.DataType] {
			return fmt.Errorf("data block %s: invalid data type %s", db.Name, db.DataType)
		}
		if db.DataType == "string" && db.Length <= 0 {
			return fmt.Errorf("data block %s: length is required for string type", db.Name)
		}
	}

	// Validate Inputs
	for i, io := range config.Inputs {
		if io.Name == "" {
			return fmt.Errorf("input %d: name is required", i)
		}
		if io.Address == "" || !strings.HasPrefix(io.Address, "I") {
			return fmt.Errorf("input %s: invalid address %s (must start with 'I')", io.Name, io.Address)
		}
		if !validTypes[io.DataType] {
			return fmt.Errorf("input %s: invalid data type %s", io.Name, io.DataType)
		}
	}

	// Validate Outputs
	for i, io := range config.Outputs {
		if io.Name == "" {
			return fmt.Errorf("output %d: name is required", i)
		}
		if io.Address == "" || !strings.HasPrefix(io.Address, "Q") {
			return fmt.Errorf("output %s: invalid address %s (must start with 'Q')", io.Name, io.Address)
		}
		if !validTypes[io.DataType] {
			return fmt.Errorf("output %s: invalid data type %s", io.Name, io.DataType)
		}
	}

	// Validate Markers
	for i, marker := range config.Markers {
		if marker.Name == "" {
			return fmt.Errorf("marker %d: name is required", i)
		}
		if marker.Address == "" || !strings.HasPrefix(marker.Address, "M") {
			return fmt.Errorf("marker %s: invalid address %s (must start with 'M')", marker.Name, marker.Address)
		}
		if !validTypes[marker.DataType] {
			return fmt.Errorf("marker %s: invalid data type %s", marker.Name, marker.DataType)
		}
	}

	return nil
}

// buildDeviceInfoList builds the DeviceInfo list from configuration
func buildDeviceInfoList(config S7Config) []ports.DeviceInfo {
	var devices []ports.DeviceInfo

	// Create single device representing the PLC
	device := ports.DeviceInfo{
		ID:   strings.ReplaceAll(config.PLC.Name, " ", "_"),
		Name: config.PLC.Name,
		Type: config.PLC.Type,
	}

	devices = append(devices, device)
	return devices
}
