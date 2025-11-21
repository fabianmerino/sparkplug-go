package modbus

import (
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// ModbusRegisterConfig represents the full Modbus registers configuration
type ModbusRegisterConfig struct {
	Devices []DeviceConfig `toml:"devices"`
}

// DeviceConfig represents the configuration of a Modbus device
type DeviceConfig struct {
	ID               string               `toml:"id"`
	Name             string               `toml:"name"`
	Type             string               `toml:"type"`
	SlaveID          byte                 `toml:"slave_id"`
	PollInterval     string               `toml:"poll_interval"`
	DiscreteInputs   []RegisterDefinition `toml:"discrete_inputs"`
	Coils            []RegisterDefinition `toml:"coils"`
	InputRegisters   []RegisterDefinition `toml:"input_registers"`
	HoldingRegisters []RegisterDefinition `toml:"holding_registers"`
}

// RegisterDefinition represents an individual Modbus register
type RegisterDefinition struct {
	Name        string  `toml:"name"`
	Address     []int   `toml:"address"`
	ByteOrder   string  `toml:"byte_order"`
	DataType    string  `toml:"data_type"`
	Scale       float64 `toml:"scale"`
	Unit        string  `toml:"unit"`
	Description string  `toml:"description"`
	Writable    bool    `toml:"writable"`
}

// LoadModbusRegisterConfig loads the Modbus register configuration from a TOML file
func LoadModbusRegisterConfig(configPath string) (*ModbusRegisterConfig, error) {
	var config ModbusRegisterConfig

	// Read config file
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("error reading config file: %w", err)
	}

	// Decode TOML
	if _, err := toml.Decode(string(data), &config); err != nil {
		return nil, fmt.Errorf("error decoding TOML config: %w", err)
	}

	return &config, nil
}

// ConvertToModbusDeviceConfig converts the TOML config into ModbusDeviceConfig structures
func (c *ModbusRegisterConfig) ConvertToModbusDeviceConfig() ([]ModbusDeviceConfig, error) {
	var devices []ModbusDeviceConfig

	for _, deviceCfg := range c.Devices {
		// Parse device type
		deviceType := DeviceType(deviceCfg.Type)
		if deviceType != DeviceTypeMeter && deviceType != DeviceTypeRecloser {
			// If unknown type, use meter as default
			log.Printf("Unknown device type %s, using 'meter' as default", deviceCfg.Type)
			deviceType = DeviceTypeMeter
		}

		// Parse polling interval
		pollInterval, err := time.ParseDuration(deviceCfg.PollInterval)
		if err != nil {
			return nil, fmt.Errorf("error parsing poll interval '%s' for device %s: %w", deviceCfg.PollInterval, deviceCfg.ID, err)
		}

		// Convert registers
		var registers []RegisterConfig

		// Process discrete inputs
		for _, reg := range deviceCfg.DiscreteInputs {
			if len(reg.Address) == 0 {
				continue
			}
			registers = append(registers, RegisterConfig{
				Name:     reg.Name,
				Address:  uint16(reg.Address[0]),
				Quantity: 1,
				Type:     "discrete",
				DataType: "bool",
				Writable: false,
			})
		}

		// Process coils
		for _, reg := range deviceCfg.Coils {
			if len(reg.Address) == 0 {
				continue
			}
			registers = append(registers, RegisterConfig{
				Name:     reg.Name,
				Address:  uint16(reg.Address[0]),
				Quantity: 1,
				Type:     "coil",
				DataType: "bool",
				Writable: reg.Writable,
			})
		}

		// Process input registers
		for _, reg := range deviceCfg.InputRegisters {
			if len(reg.Address) == 0 {
				continue
			}

			regConfig := RegisterConfig{
				Name:      reg.Name,
				Address:   uint16(reg.Address[0]),
				Quantity:  uint16(len(reg.Address)),
				Type:      "input",
				Scale:     reg.Scale,
				Unit:      reg.Unit,
				Writable:  false,
				ByteOrder: convertByteOrder(reg.ByteOrder),
			}

			regConfig.DataType = convertDataType(reg.DataType)
			registers = append(registers, regConfig)
		}

		// Process holding registers
		for _, reg := range deviceCfg.HoldingRegisters {
			if len(reg.Address) == 0 {
				continue
			}

			regConfig := RegisterConfig{
				Name:      reg.Name,
				Address:   uint16(reg.Address[0]),
				Quantity:  uint16(len(reg.Address)),
				Type:      "holding",
				Scale:     reg.Scale,
				Unit:      reg.Unit,
				Writable:  reg.Writable,
				ByteOrder: convertByteOrder(reg.ByteOrder),
			}

			regConfig.DataType = convertDataType(reg.DataType)
			registers = append(registers, regConfig)
		}

		// Create the device configuration
		deviceConfig := ModbusDeviceConfig{
			ID:           deviceCfg.ID,
			Name:         deviceCfg.Name,
			Type:         deviceType,
			SlaveID:      byte(deviceCfg.SlaveID),
			PollInterval: pollInterval,
			Registers:    registers,
		}

		devices = append(devices, deviceConfig)
	}

	return devices, nil
}

// convertByteOrder converts the byte order formats from the config file to the client's format
func convertByteOrder(byteOrder string) string {
	switch strings.ToUpper(byteOrder) {
	case "AB", "ABCD":
		return "big-endian"
	case "BA", "DCBA":
		return "little-endian"
	default:
		return "big-endian" // Default to big-endian if not specified
	}
}

// convertDataType converts the data types from the config file to the client's format
func convertDataType(dataType string) string {
	switch strings.ToUpper(dataType) {
	case "INT16":
		return "int16"
	case "UINT16":
		return "uint16"
	case "INT32":
		return "int32"
	case "UINT32":
		return "uint32"
	case "FLOAT32", "FLOAT32-IEEE":
		return "float32"
	case "STRING":
		return "string"
	case "FIXED": // Signed values in fixed-point format
		return "int16"
	case "UFIXED": // Unsigned values in fixed-point format
		return "uint16"
	default:
		return "uint16" // Default to uint16 if type is not recognized
	}
}

// ConfigFileName returns the path to the modbus register config file
func ConfigFileName() string {
	// Search different locations in order of priority
	paths := []string{
		"./modbus_register_config.toml",
		"./config/modbus_register_config.toml",
		"/etc/sparkplug-host-app/modbus_register_config.toml",
	}

	for _, path := range paths {
		if _, err := os.ReadFile(path); err == nil {
			return path
		}
	}

	// If not found, return the default path
	return "config/modbus_register_config.toml"
}
