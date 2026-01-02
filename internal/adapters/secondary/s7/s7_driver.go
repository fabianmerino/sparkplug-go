package s7

import (
	"context"
	"fmt"
	"log"
	"sync"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

// S7Driver implements the IndustrialDriver interface for Siemens S7 PLCs
type S7Driver struct {
	name           string
	configFile     string
	config         S7Config
	devices        []ports.DeviceInfo
	client         *S7Client
	dataHandler    ports.DataHandler
	commandHandler ports.CommandHandler
	mu             sync.RWMutex
	stopCh         chan struct{}
	wg             sync.WaitGroup
}

// NewS7Driver creates a new S7 driver instance
func NewS7Driver(configFile string) (ports.IndustrialDriver, error) {
	return &S7Driver{
		name:       "S7 Driver",
		configFile: configFile,
		stopCh:     make(chan struct{}),
	}, nil
}

// Name returns the driver name
func (d *S7Driver) Name() string {
	return d.name
}

// Type returns the driver type
func (d *S7Driver) Type() string {
	return "s7"
}

// Init initializes the S7 driver
func (d *S7Driver) Init(ctx context.Context) error {
	log.Printf("S7Driver: Initializing driver with config file: %s", d.configFile)

	// Load configuration
	config, deviceInfos, err := LoadS7Config(d.configFile)
	if err != nil {
		return fmt.Errorf("failed to load S7 config: %w", err)
	}

	d.config = config

	// Store devices
	d.devices = deviceInfos

	// Create S7 client
	d.client = NewS7Client(config)

	// Connect to PLC
	if err := d.client.Connect(); err != nil {
		return fmt.Errorf("failed to connect to S7 PLC: %w", err)
	}

	log.Printf("S7Driver: Initialized with %d device(s)", len(d.devices))
	return nil
}

// Start starts the S7 driver
func (d *S7Driver) Start() error {
	log.Println("S7Driver: Starting...")

	// Start polling
	d.client.StartPolling()

	// Start data change processing
	d.wg.Add(1)
	go d.processDataChanges()

	log.Println("S7Driver: Started successfully")
	return nil
}

// Stop stops the S7 driver
func (d *S7Driver) Stop() error {
	log.Println("S7Driver: Stopping...")

	close(d.stopCh)
	d.wg.Wait()

	if d.client != nil {
		if err := d.client.Disconnect(); err != nil {
			log.Printf("S7Driver: Error disconnecting client: %v", err)
		}
	}

	log.Println("S7Driver: Stopped")
	return nil
}

// GetDevices returns the list of devices managed by this driver
func (d *S7Driver) GetDevices() []ports.DeviceInfo {
	return d.devices
}

// RegisterDataHandler registers a callback for data updates
func (d *S7Driver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandler = handler
}

// RegisterCommandHandler registers a callback for command execution
func (d *S7Driver) RegisterCommandHandler(handler ports.CommandHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.commandHandler = handler
}

// ExecuteCommand executes a write command
func (d *S7Driver) ExecuteCommand(deviceID, command string, value any) error {
	log.Printf("S7Driver: Executing command for device %s: %s = %v", deviceID, command, value)

	// Find the corresponding DB configuration
	for _, db := range d.config.DataBlocks {
		if db.Name == command && db.Writable {
			return d.client.WriteDB(db.DBNumber, db.Offset, value, db.DataType)
		}
	}

	// Check outputs
	for _, output := range d.config.Outputs {
		if output.Name == command && output.Writable {
			// TODO: Implement write to outputs
			return fmt.Errorf("write to outputs not yet implemented")
		}
	}

	// Check markers
	for _, marker := range d.config.Markers {
		if marker.Name == command && marker.Writable {
			// TODO: Implement write to markers
			return fmt.Errorf("write to markers not yet implemented")
		}
	}

	return fmt.Errorf("command %s not found or not writable", command)
}

// ReloadConfig reloads the driver configuration from file
func (d *S7Driver) ReloadConfig(configPath string) error {
	log.Printf("S7Driver: Reloading config from: %s", configPath)

	// Load new configuration
	config, deviceInfos, err := LoadS7Config(configPath)
	if err != nil {
		return fmt.Errorf("failed to reload S7 config: %w", err)
	}

	d.mu.Lock()
	d.config = config
	d.configFile = configPath

	// Update devices
	d.devices = deviceInfos
	d.mu.Unlock()

	log.Println("S7Driver: Config reloaded successfully")
	return nil
}

// IsConnected returns the connection status
func (d *S7Driver) IsConnected() bool {
	if d.client == nil {
		return false
	}
	return d.client.IsConnected()
}

// processDataChanges processes data change events from the S7 client
func (d *S7Driver) processDataChanges() {
	defer d.wg.Done()

	dataCh := d.client.GetDataChangeChan()

	for {
		select {
		case <-d.stopCh:
			return
		case event := <-dataCh:
			d.handleDataChange(event)
		}
	}
}

// handleDataChange handles a single data change event
func (d *S7Driver) handleDataChange(event DataChangeEvent) {
	d.mu.RLock()
	handler := d.dataHandler
	d.mu.RUnlock()

	if handler == nil {
		return
	}

	// Convert to MetricPayload
	metrics := d.convertEventToMetrics(event)
	if metrics == nil {
		return
	}

	// Call handler
	if err := handler(event.DeviceID, metrics); err != nil {
		log.Printf("S7Driver: Error in data handler: %v", err)
	}
}

// convertEventToMetrics converts an S7 data change event to MetricPayload
func (d *S7Driver) convertEventToMetrics(event DataChangeEvent) []ports.MetricPayload {
	sparkplugType := d.mapS7DataType(event.DataType)
	if sparkplugType == "" {
		log.Printf("S7Driver: Unsupported data type %s for metric %s", event.DataType, event.TagName)
		return nil
	}

	payload := ports.MetricPayload{
		Name:      event.TagName,
		Value:     event.Value,
		DataType:  sparkplugType,
		Timestamp: event.Timestamp.UnixMilli(),
	}

	return []ports.MetricPayload{payload}
}

// mapS7DataType maps S7 data types to Sparkplug B data types
func (d *S7Driver) mapS7DataType(s7Type string) string {
	switch s7Type {
	case "bool":
		return "Boolean"
	case "byte":
		return "UInt8"
	case "int16":
		return "Int16"
	case "int32":
		return "Int32"
	case "uint16":
		return "UInt16"
	case "uint32":
		return "UInt32"
	case "float32":
		return "Float"
	case "string":
		return "String"
	default:
		return ""
	}
}
