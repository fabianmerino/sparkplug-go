package modbus

import (
	"context"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

// ModbusDriver implements the ports.IndustrialDriver interface for Modbus protocol
type ModbusDriver struct {
	ports.Sealed
	name           string
	configPath     string
	config         *ModbusFileConfig
	client         *ModbusClient
	ctx            context.Context
	cancel         context.CancelFunc
	dataHandlers   []ports.DataHandler
	commandHandler ports.CommandHandler
	mu             sync.RWMutex
	isRunning      bool
}

// NewModbusDriver creates a new Modbus driver instance
func NewModbusDriver(configPath string) (ports.IndustrialDriver, error) {
	config, err := LoadModbusConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load modbus config: %w", err)
	}

	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid modbus config: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &ModbusDriver{
		name:         fmt.Sprintf("modbus-%s", config.Connection.Address),
		configPath:   configPath,
		config:       config,
		ctx:          ctx,
		cancel:       cancel,
		dataHandlers: make([]ports.DataHandler, 0),
	}, nil
}

// Name returns the driver name
func (d *ModbusDriver) Name() string {
	return d.name
}

// Type returns the driver type
func (d *ModbusDriver) Type() string {
	return "modbus"
}

// Init initializes the Modbus driver
func (d *ModbusDriver) Init(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Configure connection
	conn := d.config.Connection
	var err error

	if conn.Type == "tcp" {
		// Create TCP client
		d.client, err = NewModbusTCPClient(fmt.Sprintf("tcp://%s", conn.Address))
		if err != nil {
			return fmt.Errorf("failed to create modbus TCP client: %w", err)
		}
	} else if conn.Type == "rtu" {
		// Create RTU client
		d.client = NewModbusClient()
		d.client.Controller = fmt.Sprintf("file://%s", conn.SerialPort)
		d.client.BaudRate = conn.BaudRate
		d.client.DataBits = conn.DataBits
		d.client.Parity = conn.Parity
		d.client.StopBits = conn.StopBits
	} else {
		return fmt.Errorf("unsupported connection type: %s", conn.Type)
	}

	// Set timeout and transmission mode
	d.client.Timeout = conn.Timeout
	d.client.TransmissionMode = conn.TransmissionMode

	// Initialize the client (creates handler)
	if err := d.client.InitClient(); err != nil {
		return fmt.Errorf("failed to initialize modbus client: %w", err)
	}

	// Connect to Modbus
	if err := d.client.Connect(); err != nil {
		return fmt.Errorf("failed to connect to modbus: %w", err)
	}

	log.Printf("ModbusDriver: Connected to %s (%s)", d.client.Controller, conn.Type)
	return nil
}

// Start begins polling configured devices
func (d *ModbusDriver) Start() error {
	d.mu.Lock()
	if d.isRunning {
		d.mu.Unlock()
		return fmt.Errorf("driver already running")
	}
	d.isRunning = true
	d.mu.Unlock()

	// Start polling goroutine for each device
	for _, device := range d.config.Devices {
		go d.pollDevice(device)
	}

	log.Printf("ModbusDriver: Started polling %d devices", len(d.config.Devices))
	return nil
}

// Stop halts polling and closes connections
func (d *ModbusDriver) Stop() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.isRunning {
		return nil
	}

	d.cancel()
	d.isRunning = false

	if d.client != nil {
		if err := d.client.Disconnect(); err != nil {
			log.Printf("ModbusDriver: Error disconnecting: %v", err)
		}
	}

	log.Printf("ModbusDriver: Stopped")
	return nil
}

// IsConnected returns the connection status
func (d *ModbusDriver) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.client != nil && d.client.isConnected
}

// GetDevices returns information about all configured devices
func (d *ModbusDriver) GetDevices() []ports.DeviceInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.config.ToDeviceInfoList()
}

// RegisterDataHandler registers a callback for when new data is received
func (d *ModbusDriver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandlers = append(d.dataHandlers, handler)
}

// RegisterCommandHandler registers a callback for executing commands
func (d *ModbusDriver) RegisterCommandHandler(handler ports.CommandHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.commandHandler = handler
}

// ExecuteCommand executes a write command to a device
func (d *ModbusDriver) ExecuteCommand(deviceID, command string, value any) error {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.client == nil {
		return fmt.Errorf("modbus client not initialized")
	}

	// Find device
	var targetDevice *ModbusDevice
	for _, dev := range d.config.Devices {
		if dev.ID == deviceID {
			targetDevice = &dev
			break
		}
	}

	if targetDevice == nil {
		return fmt.Errorf("device %s not found", deviceID)
	}

	// Find register to write
	var targetReg *ModbusRegister
	for _, reg := range targetDevice.Registers.Coils {
		if reg.Name == command && reg.Writable {
			targetReg = &reg
			break
		}
	}
	if targetReg == nil {
		for _, reg := range targetDevice.Registers.HoldingRegisters {
			if reg.Name == command && reg.Writable {
				targetReg = &reg
				break
			}
		}
	}

	if targetReg == nil {
		return fmt.Errorf("writable register %s not found in device %s", command, deviceID)
	}

	// Execute write based on register type
	// This is a simplified implementation - you'd need to add the actual write logic
	log.Printf("ModbusDriver: Execute command %s on device %s with value %v", command, deviceID, value)
	return fmt.Errorf("command execution not yet implemented")
}

// ReloadConfig reloads the driver configuration from file
func (d *ModbusDriver) ReloadConfig(configPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	log.Printf("ModbusDriver: Reloading configuration from %s", configPath)

	newConfig, err := LoadModbusConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to reload config: %w", err)
	}

	if err := newConfig.Validate(); err != nil {
		return fmt.Errorf("invalid reloaded config: %w", err)
	}

	// Check if connection settings changed
	connectionChanged := d.config.Connection != newConfig.Connection

	if connectionChanged {
		log.Printf("ModbusDriver: Connection settings changed, reconnecting...")
		if d.client != nil {
			d.client.Disconnect()
		}

		// Update config
		d.config = newConfig
		d.configPath = configPath

		// Reinitialize
		if err := d.Init(d.ctx); err != nil {
			return fmt.Errorf("failed to reinitialize after config reload: %w", err)
		}

		// Restart if was running
		if d.isRunning {
			d.isRunning = false
			if err := d.Start(); err != nil {
				return fmt.Errorf("failed to restart after config reload: %w", err)
			}
		}
	} else {
		// Just update config without reconnecting
		d.config = newConfig
		d.configPath = configPath
	}

	log.Printf("ModbusDriver: Configuration reloaded successfully")
	return nil
}

// pollDevice polls a single device at its configured interval
func (d *ModbusDriver) pollDevice(device ModbusDevice) {
	ticker := time.NewTicker(device.PollInterval)
	defer ticker.Stop()

	log.Printf("ModbusDriver: Started polling device %s (slave %d) every %v", device.ID, device.SlaveID, device.PollInterval)

	for {
		select {
		case <-d.ctx.Done():
			log.Printf("ModbusDriver: Stopped polling device %s", device.ID)
			return
		case <-ticker.C:
			if err := d.readDevice(device); err != nil {
				log.Printf("ModbusDriver: Error reading device %s: %v", device.ID, err)
			}
		}
	}
}

// readDevice reads all registers from a device and publishes metrics
func (d *ModbusDriver) readDevice(device ModbusDevice) error {
	metrics := make([]ports.MetricPayload, 0)
	now := time.Now().UnixMilli()

	// Read discrete inputs
	for _, reg := range device.Registers.DiscreteInputs {
		if len(reg.Address) == 0 {
			continue
		}
		results, err := d.client.client.ReadDiscreteInputs(context.Background(), reg.Address[0], uint16(len(reg.Address)))
		if err != nil {
			log.Printf("ModbusDriver: Error reading discrete input %s: %v", reg.Name, err)
			continue
		}
		for i, val := range results {
			metrics = append(metrics, ports.MetricPayload{
				Name:      reg.Name,
				DataType:  d.mapModbusDataType(reg.DataType),
				Value:     val != 0, // Convert uint8 to bool
				Timestamp: now,
			})
			_ = i // Use index if needed for array registers
			break // For now, just use first value
		}
	}

	// Read coils
	for _, reg := range device.Registers.Coils {
		if len(reg.Address) == 0 {
			continue
		}
		results, err := d.client.client.ReadCoils(context.Background(), reg.Address[0], uint16(len(reg.Address)))
		if err != nil {
			log.Printf("ModbusDriver: Error reading coil %s: %v", reg.Name, err)
			continue
		}
		for _, val := range results {
			metrics = append(metrics, ports.MetricPayload{
				Name:      reg.Name,
				DataType:  d.mapModbusDataType(reg.DataType),
				Value:     val != 0, // Convert uint8 to bool
				Timestamp: now,
			})
			break // For now, just use first value
		}
	}

	// Read input registers (simplified - needs proper data type handling)
	for _, reg := range device.Registers.InputRegisters {
		if len(reg.Address) == 0 {
			continue
		}
		// Determine quantity based on data type
		quantity := uint16(len(reg.Address))
		results, err := d.client.client.ReadInputRegisters(context.Background(), reg.Address[0], quantity)
		if err != nil {
			log.Printf("ModbusDriver: Error reading input register %s: %v", reg.Name, err)
			continue
		}

		value := d.parseRegisterValue(results, reg.DataType, reg.ByteOrder, reg.Scale)
		metrics = append(metrics, ports.MetricPayload{
			Name:      reg.Name,
			DataType:  d.mapModbusDataType(reg.DataType),
			Value:     value,
			Timestamp: now,
		})
	}

	// Read holding registers
	for _, reg := range device.Registers.HoldingRegisters {
		if len(reg.Address) == 0 {
			continue
		}
		quantity := uint16(len(reg.Address))
		results, err := d.client.ReadHoldingRegisters(device.SlaveID, reg.Address[0], quantity)
		if err != nil {
			log.Printf("ModbusDriver: Error reading holding register %s: %v", reg.Name, err)
			continue
		}

		// Convert []uint16 to []byte
		bytes := make([]byte, len(results)*2)
		for i, val := range results {
			binary.BigEndian.PutUint16(bytes[i*2:], val)
		}

		value := d.parseRegisterValue(bytes, reg.DataType, reg.ByteOrder, reg.Scale)
		metrics = append(metrics, ports.MetricPayload{
			Name:      reg.Name,
			DataType:  d.mapModbusDataType(reg.DataType),
			Value:     value,
			Timestamp: now,
		})
	}

	// Publish metrics via registered handlers
	d.mu.RLock()
	handlers := d.dataHandlers
	d.mu.RUnlock()

	for _, handler := range handlers {
		if err := handler(device.ID, metrics); err != nil {
			log.Printf("ModbusDriver: Error in data handler for device %s: %v", device.ID, err)
		}
	}

	return nil
}

// parseRegisterValue converts raw register data to typed value
func (d *ModbusDriver) parseRegisterValue(data []byte, dataType, byteOrder string, scale float64) any {
	if len(data) == 0 {
		return nil
	}

	// Simple implementation - extend based on your needs
	switch dataType {
	case "BOOLEAN", "BOOL8":
		return data[0] != 0
	case "INT16":
		if len(data) >= 2 {
			val := int16(binary.BigEndian.Uint16(data[0:2]))
			return float64(val) * scale
		}
	case "UINT16":
		if len(data) >= 2 {
			val := binary.BigEndian.Uint16(data[0:2])
			return float64(val) * scale
		}
	case "INT32":
		if len(data) >= 4 {
			val := int32(binary.BigEndian.Uint32(data[0:4]))
			return float64(val) * scale
		}
	case "UINT32":
		if len(data) >= 4 {
			val := binary.BigEndian.Uint32(data[0:4])
			return float64(val) * scale
		}
	case "FIXED", "UFIXED":
		if len(data) >= 2 {
			val := binary.BigEndian.Uint16(data[0:2])
			return float64(val) * scale
		}
	case "FLOAT32-IEEE", "FLOAT32":
		if len(data) >= 4 {
			bits := binary.BigEndian.Uint32(data[0:4])
			return float64(math.Float32frombits(bits)) * scale
		}
	case "STRING":
		return string(data)
	}

	return nil
}

// mapModbusDataType converts Modbus data type string to Sparkplug domain.MetricDataType format
func (d *ModbusDriver) mapModbusDataType(modbusType string) string {
	switch modbusType {
	case "INT8":
		return "Int8"
	case "UINT8":
		return "UInt8"
	case "INT16":
		return "Int16"
	case "UINT16":
		return "UInt16"
	case "INT32":
		return "Int32"
	case "UINT32":
		return "UInt32"
	case "INT64":
		return "Int64"
	case "UINT64":
		return "UInt64"
	case "FLOAT", "FLOAT32", "FLOAT32-IEEE":
		return "Float"
	case "DOUBLE":
		return "Double"
	case "BOOLEAN", "BOOL", "BOOL8":
		return "Boolean"
	case "STRING":
		return "String"
	case "BYTES", "BYTESTRING":
		return "Bytes"
	case "FIXED", "UFIXED":
		return "Float" // Fixed-point as Float for simplicity
	default:
		return modbusType // Return as-is if no mapping found
	}
}
