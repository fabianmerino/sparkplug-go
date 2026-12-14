package s7

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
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
	Bit         int    `yaml:"bit,omitempty"`      // Bit number (0-7) for bool tags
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

// LoadS7Config loads and validates the S7 configuration from a YAML file.
// Defaults (poll interval) are applied to the returned configuration.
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
	if config.PLC.PollInterval <= 0 {
		config.PLC.PollInterval = 1000 // default: 1 second
	}

	if err := validateConfig(config); err != nil {
		return S7Config{}, nil, fmt.Errorf("S7 configuration validation failed: %w", err)
	}

	return config, buildDeviceInfoList(config), nil
}

var validTypes = map[string]bool{
	"bool": true, "byte": true,
	"int16": true, "int32": true,
	"uint16": true, "uint32": true,
	"float32": true, "string": true,
}

// validateConfig validates the S7 configuration; every tag must resolve.
func validateConfig(config S7Config) error {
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
	_, err := config.tags()
	return err
}

// tags resolves every configured variable, checking data types, addresses
// and name uniqueness.
func (config S7Config) tags() ([]tag, error) {
	var out []tag
	seen := map[string]bool{}
	add := func(t tag) error {
		if t.Name == "" {
			return fmt.Errorf("tag at %s: name is required", t.Address)
		}
		if seen[t.Name] {
			return fmt.Errorf("duplicate tag name %q", t.Name)
		}
		seen[t.Name] = true
		if !validTypes[t.DataType] {
			return fmt.Errorf("tag %s: invalid data type %q", t.Name, t.DataType)
		}
		if t.DataType == "string" && (t.Length <= 0 || t.Length > 254) {
			return fmt.Errorf("tag %s: length (1-254) is required for string type", t.Name)
		}
		out = append(out, t)
		return nil
	}

	for _, db := range config.DataBlocks {
		if db.DBNumber <= 0 {
			return nil, fmt.Errorf("data block %s: db_number must be > 0", db.Name)
		}
		if db.Offset < 0 {
			return nil, fmt.Errorf("data block %s: offset must be >= 0", db.Name)
		}
		if db.Bit < 0 || db.Bit > 7 {
			return nil, fmt.Errorf("data block %s: bit must be 0-7", db.Name)
		}
		t := tag{
			Name: db.Name, DataType: db.DataType, Area: areaDB, DBNumber: db.DBNumber,
			Start: db.Offset, Length: db.Length, Writable: db.Writable, Description: db.Description,
			Address: fmt.Sprintf("DB%d.DBB%d", db.DBNumber, db.Offset),
		}
		if db.DataType == "bool" {
			t.IsBit, t.Bit = true, uint(db.Bit)
			t.Address = fmt.Sprintf("DB%d.DBX%d.%d", db.DBNumber, db.Offset, db.Bit)
		}
		if err := add(t); err != nil {
			return nil, err
		}
	}

	absolute := func(kind string, area int, name, address, dataType string, writable bool, desc string) error {
		addr, err := parseS7Address(address)
		if err != nil {
			return fmt.Errorf("%s %s: %w", kind, name, err)
		}
		if addr.Area != area {
			return fmt.Errorf("%s %s: address %s is not in the %s area", kind, name, address, kind)
		}
		if addr.IsBit && dataType != "bool" {
			return fmt.Errorf("%s %s: bit address %s requires data type bool", kind, name, address)
		}
		if dataType == "string" {
			return fmt.Errorf("%s %s: string is only supported in data blocks", kind, name)
		}
		return add(tag{
			Name: name, DataType: dataType, Area: area, Start: addr.Start, Bit: addr.Bit,
			IsBit: addr.IsBit, Width: addr.Width, Writable: writable, Address: address, Description: desc,
		})
	}
	for _, io := range config.Inputs {
		if err := absolute("input", areaInputs, io.Name, io.Address, io.DataType, false, io.Description); err != nil {
			return nil, err
		}
	}
	for _, io := range config.Outputs {
		if err := absolute("output", areaOutputs, io.Name, io.Address, io.DataType, io.Writable, io.Description); err != nil {
			return nil, err
		}
	}
	for _, m := range config.Markers {
		if err := absolute("marker", areaMarkers, m.Name, m.Address, m.DataType, m.Writable, m.Description); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// deviceID is the Sparkplug device ID of the PLC: its name with characters
// that are not valid in a topic level replaced.
func (config S7Config) deviceID() string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '/', '+', '#':
			return '_'
		}
		return r
	}, config.PLC.Name)
}

// sparkplugType maps an S7 data type to its Sparkplug B data type.
func sparkplugType(s7Type string) domain.MetricDataType {
	switch s7Type {
	case "bool":
		return domain.MetricDataTypeBoolean
	case "byte":
		return domain.MetricDataTypeUInt8
	case "int16":
		return domain.MetricDataTypeInt16
	case "int32":
		return domain.MetricDataTypeInt32
	case "uint16":
		return domain.MetricDataTypeUInt16
	case "uint32":
		return domain.MetricDataTypeUInt32
	case "float32":
		return domain.MetricDataTypeFloat
	case "string":
		return domain.MetricDataTypeString
	default:
		return domain.MetricDataTypeUnknown
	}
}

// buildDeviceInfoList describes the PLC as a single Sparkplug device whose
// metrics are the configured tags.
func buildDeviceInfoList(config S7Config) []ports.DeviceInfo {
	tags, _ := config.tags()
	metrics := make([]ports.MetricInfo, 0, len(tags))
	for _, t := range tags {
		metrics = append(metrics, ports.MetricInfo{
			Name:        t.Name,
			DataType:    sparkplugType(t.DataType),
			Address:     t.Address,
			Description: t.Description,
			Writable:    t.Writable,
		})
	}
	return []ports.DeviceInfo{{
		ID:           config.deviceID(),
		Name:         config.PLC.Name,
		Type:         config.PLC.Type,
		PollInterval: time.Duration(config.PLC.PollInterval) * time.Millisecond,
		Metrics:      metrics,
	}}
}
