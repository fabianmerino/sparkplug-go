package modbus

import (
	"fmt"
	"os"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/go-playground/validator/v10"
	"gopkg.in/yaml.v3"
)

// ModbusFileConfig represents the root structure of the modbus YAML config file
type ModbusFileConfig struct {
	ports.Sealed
	Connection ModbusConnection `yaml:"connection" validate:"required"`
	Devices    []ModbusDevice   `yaml:"devices" validate:"required,dive"`
}

// ModbusConnection defines the Modbus connection parameters
type ModbusConnection struct {
	Type             string        `yaml:"type" validate:"required,oneof=tcp rtu"`
	Address          string        `yaml:"address" validate:"required_if=Type tcp"`
	SerialPort       string        `yaml:"serial_port" validate:"required_if=Type rtu"`
	BaudRate         int           `yaml:"baud_rate"`
	DataBits         int           `yaml:"data_bits"`
	Parity           string        `yaml:"parity"`
	StopBits         int           `yaml:"stop_bits"`
	Timeout          time.Duration `yaml:"timeout"`
	TransmissionMode string        `yaml:"transmission_mode" validate:"oneof=auto TCP RTUOverTCP RTU ASCII"`
}

// ModbusDevice represents a single Modbus device/slave
type ModbusDevice struct {
	ID           string                `yaml:"id" validate:"required"`
	Name         string                `yaml:"name" validate:"required"`
	Type         string                `yaml:"type"`
	SlaveID      uint8                 `yaml:"slave_id" validate:"required,min=1,max=247"`
	PollInterval time.Duration         `yaml:"poll_interval" validate:"required"`
	Registers    ModbusDeviceRegisters `yaml:"registers"`
}

// ModbusDeviceRegisters contains all register types for a device
type ModbusDeviceRegisters struct {
	DiscreteInputs   []ModbusRegister `yaml:"discrete_inputs" validate:"dive"`
	Coils            []ModbusRegister `yaml:"coils" validate:"dive"`
	InputRegisters   []ModbusRegister `yaml:"input_registers" validate:"dive"`
	HoldingRegisters []ModbusRegister `yaml:"holding_registers" validate:"dive"`
}

// ModbusRegister represents a single register configuration
type ModbusRegister struct {
	Name        string   `yaml:"name" validate:"required"`
	Address     []uint16 `yaml:"address" validate:"required,min=1"`
	ByteOrder   string   `yaml:"byte_order" validate:"omitempty,oneof=AB BA ABCD CDAB BADC DCBA"`
	DataType    string   `yaml:"data_type" validate:"required,oneof=INT16 UINT16 INT32 UINT32 FLOAT32 FIXED UFIXED STRING FLOAT32-IEEE BOOL8 BOOLEAN"`
	Scale       float64  `yaml:"scale"`
	Unit        string   `yaml:"unit"`
	Writable    bool     `yaml:"writable"`
	Description string   `yaml:"description"`
}

// LoadModbusConfig loads and validates a Modbus device configuration from YAML file
func LoadModbusConfig(configPath string) (*ModbusFileConfig, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read modbus config file: %w", err)
	}

	var config ModbusFileConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse modbus config YAML: %w", err)
	}

	// Set defaults
	if config.Connection.Timeout == 0 {
		config.Connection.Timeout = 5 * time.Second
	}
	if config.Connection.TransmissionMode == "" {
		config.Connection.TransmissionMode = "auto"
	}
	if config.Connection.Type == "rtu" {
		if config.Connection.BaudRate == 0 {
			config.Connection.BaudRate = 9600
		}
		if config.Connection.DataBits == 0 {
			config.Connection.DataBits = 8
		}
		if config.Connection.Parity == "" {
			config.Connection.Parity = "N"
		}
		if config.Connection.StopBits == 0 {
			config.Connection.StopBits = 1
		}
	}

	// Set default scale to 1.0 if not specified
	for i := range config.Devices {
		for j := range config.Devices[i].Registers.DiscreteInputs {
			if config.Devices[i].Registers.DiscreteInputs[j].Scale == 0 {
				config.Devices[i].Registers.DiscreteInputs[j].Scale = 1.0
			}
		}
		for j := range config.Devices[i].Registers.Coils {
			if config.Devices[i].Registers.Coils[j].Scale == 0 {
				config.Devices[i].Registers.Coils[j].Scale = 1.0
			}
		}
		for j := range config.Devices[i].Registers.InputRegisters {
			if config.Devices[i].Registers.InputRegisters[j].Scale == 0 {
				config.Devices[i].Registers.InputRegisters[j].Scale = 1.0
			}
		}
		for j := range config.Devices[i].Registers.HoldingRegisters {
			if config.Devices[i].Registers.HoldingRegisters[j].Scale == 0 {
				config.Devices[i].Registers.HoldingRegisters[j].Scale = 1.0
			}
		}
	}

	return &config, nil
}

// Validate validates the Modbus configuration: struct rules, unique device
// IDs and unique metric names per device.
func (c *ModbusFileConfig) Validate() error {
	if len(c.Devices) == 0 {
		return fmt.Errorf("no devices configured")
	}
	if err := validator.New().Struct(c); err != nil {
		return err
	}
	ids := make(map[string]bool, len(c.Devices))
	for _, dev := range c.Devices {
		if ids[dev.ID] {
			return fmt.Errorf("duplicate device id %q", dev.ID)
		}
		ids[dev.ID] = true
		names := map[string]bool{}
		for _, group := range [][]ModbusRegister{dev.Registers.DiscreteInputs, dev.Registers.Coils, dev.Registers.InputRegisters, dev.Registers.HoldingRegisters} {
			for _, reg := range group {
				if names[reg.Name] {
					return fmt.Errorf("device %s: duplicate register name %q", dev.ID, reg.Name)
				}
				names[reg.Name] = true
			}
		}
	}
	return nil
}

// GetConfigPath returns the configuration file path (implements ports.DriverConfig)
func (c *ModbusFileConfig) GetConfigPath() string {
	// This would need to be set when loading
	return ""
}

// ToDeviceInfoList converts ModbusDevice list to ports.DeviceInfo list
func (c *ModbusFileConfig) ToDeviceInfoList() []ports.DeviceInfo {
	devices := make([]ports.DeviceInfo, 0, len(c.Devices))
	for _, dev := range c.Devices {
		devices = append(devices, dev.ToDeviceInfo())
	}
	return devices
}

// ToDeviceInfo converts a ModbusDevice to ports.DeviceInfo
func (d *ModbusDevice) ToDeviceInfo() ports.DeviceInfo {
	metrics := make([]ports.MetricInfo, 0)

	// Add discrete inputs
	for _, reg := range d.Registers.DiscreteInputs {
		metrics = append(metrics, ports.MetricInfo{
			Name:        reg.Name,
			DataType:    sparkplugType(reg, true),
			Address:     fmt.Sprintf("%v", reg.Address),
			Unit:        reg.Unit,
			Description: reg.Description,
			Writable:    false,
		})
	}

	// Add coils
	for _, reg := range d.Registers.Coils {
		metrics = append(metrics, ports.MetricInfo{
			Name:        reg.Name,
			DataType:    sparkplugType(reg, true),
			Address:     fmt.Sprintf("%v", reg.Address),
			Unit:        reg.Unit,
			Description: reg.Description,
			Writable:    reg.Writable,
		})
	}

	// Add input registers
	for _, reg := range d.Registers.InputRegisters {
		metrics = append(metrics, ports.MetricInfo{
			Name:        reg.Name,
			DataType:    sparkplugType(reg, false),
			Address:     fmt.Sprintf("%v", reg.Address),
			Unit:        reg.Unit,
			Description: reg.Description,
			Writable:    false,
		})
	}

	// Add holding registers
	for _, reg := range d.Registers.HoldingRegisters {
		metrics = append(metrics, ports.MetricInfo{
			Name:        reg.Name,
			DataType:    sparkplugType(reg, false),
			Address:     fmt.Sprintf("%v", reg.Address),
			Unit:        reg.Unit,
			Description: reg.Description,
			Writable:    reg.Writable,
		})
	}

	return ports.DeviceInfo{
		ID:           d.ID,
		Name:         d.Name,
		Type:         d.Type,
		Status:       "configured",
		PollInterval: d.PollInterval,
		Metrics:      metrics,
	}
}
