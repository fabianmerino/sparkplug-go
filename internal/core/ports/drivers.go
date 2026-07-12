package ports

import (
	"context"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
)

// IndustrialDriver defines the interface for industrial protocol drivers
// (Modbus, OPC-UA, DNP3, EtherNet/IP, Siemens S7, etc.)
type IndustrialDriver interface {
	// Name returns the unique name/identifier of this driver instance
	Name() string

	// Type returns the protocol type (modbus, opcua, dnp3, etc.)
	Type() string

	// Init initializes the driver with the provided context
	Init(ctx context.Context) error

	// Start begins polling/data collection from devices
	Start() error

	// Stop halts polling and closes connections
	Stop() error

	// IsConnected returns the current connection status
	IsConnected() bool

	// GetDevices returns information about all configured devices
	GetDevices() []DeviceInfo

	// RegisterDataHandler registers a callback for when new data is received
	RegisterDataHandler(handler DataHandler)

	// RegisterCommandHandler registers a callback for executing commands
	RegisterCommandHandler(handler CommandHandler)

	// ExecuteCommand executes a write command to a device
	ExecuteCommand(deviceID, command string, value any) error

	// ReloadConfig reloads the driver configuration from file
	ReloadConfig(configPath string) error

	private()
}

// DeviceInfo contains metadata about a device managed by a driver
type DeviceInfo struct {
	ID           string
	Name         string
	Type         string
	Status       string
	PollInterval time.Duration
	LastSeen     time.Time
	Metrics      []MetricInfo
}

// MetricInfo contains metadata about a metric from a device
type MetricInfo struct {
	Name        string
	DataType    domain.MetricDataType
	Address     string
	Unit        string
	Description string
	Writable    bool
}

// DataHandler is called when new data is received from a device
type DataHandler func(deviceID string, metrics []MetricPayload) error

// CommandHandler is called when a command needs to be executed on a device
type CommandHandler func(deviceID, command string, value any) error

// DriverConfig is the interface for driver-specific configuration
type DriverConfig interface {
	Validate() error
	GetConfigPath() string

	private()
}
