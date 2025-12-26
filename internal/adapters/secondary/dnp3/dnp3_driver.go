package dnp3

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

// DNP3Driver implements the IndustrialDriver interface for DNP3 protocol
type DNP3Driver struct {
	name         string
	configPath   string
	config       *DNP3FileConfig
	devices      []ports.DeviceInfo
	client       *DNP3Client
	dataHandler  ports.DataHandler
	mu           sync.RWMutex
	stopChan     chan struct{}
	wg           sync.WaitGroup
}

// NewDNP3Driver creates a new DNP3 driver
func NewDNP3Driver(configPath string) (ports.IndustrialDriver, error) {
	config, devices, err := LoadDNP3Config(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load DNP3 config: %w", err)
	}

	return &DNP3Driver{
		name:       "DNP3 Driver",
		configPath: configPath,
		config:     config,
		devices:    devices,
		stopChan:   make(chan struct{}),
	}, nil
}

// Name returns the driver name
func (d *DNP3Driver) Name() string {
	return d.name
}

// Type returns the driver type
func (d *DNP3Driver) Type() string {
	return "dnp3"
}

// Init initializes the DNP3 driver
func (d *DNP3Driver) Init(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Create DNP3 client
	d.client = NewDNP3Client(&d.config.Connection, d.config.Master.Address)

	// Register all outstations
	for _, outstation := range d.config.Outstations {
		d.client.RegisterOutstation(outstation.Address)
	}

	// Connect to DNP3
	if err := d.client.Connect(); err != nil {
		return fmt.Errorf("failed to connect to DNP3: %w", err)
	}

	// Enable unsolicited if configured
	if d.config.Master.EnableUnsolicited {
		for _, outstation := range d.config.Outstations {
			if err := d.client.EnableUnsolicited(outstation.Address); err != nil {
				log.Printf("DNP3Driver: Failed to enable unsolicited for outstation %d: %v", 
					outstation.Address, err)
			}
		}
	}

	log.Printf("DNP3Driver: Initialized with %d outstations", len(d.config.Outstations))
	return nil
}

// Start begins polling outstations
func (d *DNP3Driver) Start() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.client.IsConnected() {
		return fmt.Errorf("DNP3 client not connected")
	}

	// Start a polling goroutine for each outstation
	for _, outstation := range d.config.Outstations {
		d.wg.Add(1)
		go d.pollOutstation(outstation)
	}

	log.Printf("DNP3Driver: Started polling %d outstations", len(d.config.Outstations))
	return nil
}

// Stop stops the driver
func (d *DNP3Driver) Stop() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Signal all goroutines to stop
	close(d.stopChan)

	// Wait for all goroutines to finish
	d.wg.Wait()

	// Disconnect from DNP3
	if d.client != nil {
		if err := d.client.Disconnect(); err != nil {
			log.Printf("DNP3Driver: Error disconnecting: %v", err)
		}
	}

	log.Printf("DNP3Driver: Stopped")
	return nil
}

// IsConnected returns true if connected to DNP3 network
func (d *DNP3Driver) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.client == nil {
		return false
	}
	return d.client.IsConnected()
}

// GetDevices returns the list of configured outstations
func (d *DNP3Driver) GetDevices() []ports.DeviceInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.devices
}

// RegisterDataHandler registers a callback for data updates
func (d *DNP3Driver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandler = handler
}

// RegisterCommandHandler registers a callback for commands (not used in DNP3)
func (d *DNP3Driver) RegisterCommandHandler(handler ports.CommandHandler) {
	// DNP3 doesn't need command handler - commands are executed directly
}

// ExecuteCommand executes a write command to an outstation
func (d *DNP3Driver) ExecuteCommand(deviceID, metricName string, value any) error {
	d.mu.RLock()
	defer d.mu.RUnlock()

	// Find outstation
	var outstation *DNP3Outstation
	for _, os := range d.config.Outstations {
		if os.ID == deviceID {
			outstation = &os
			break
		}
	}
	if outstation == nil {
		return fmt.Errorf("outstation %s not found", deviceID)
	}

	// Find point
	var point *DNP3Point
	var pointType string

	for _, p := range outstation.Points.BinaryOutputs {
		if p.Name == metricName && p.Writable {
			point = &p
			pointType = "binary_output"
			break
		}
	}
	if point == nil {
		for _, p := range outstation.Points.AnalogOutputs {
			if p.Name == metricName && p.Writable {
				point = &p
				pointType = "analog_output"
				break
			}
		}
	}

	if point == nil {
		return fmt.Errorf("writable point %s not found in outstation %s", metricName, deviceID)
	}

	// Execute command based on point type
	switch pointType {
	case "binary_output":
		boolVal, ok := value.(bool)
		if !ok {
			return fmt.Errorf("binary output requires boolean value, got %T", value)
		}
		if err := d.client.WriteBinaryOutput(outstation.Address, point.Index, boolVal); err != nil {
			return fmt.Errorf("failed to write binary output: %w", err)
		}

	case "analog_output":
		floatVal, err := d.toFloat64(value)
		if err != nil {
			return fmt.Errorf("failed to convert value to float64: %w", err)
		}
		if err := d.client.WriteAnalogOutput(outstation.Address, point.Index, floatVal); err != nil {
			return fmt.Errorf("failed to write analog output: %w", err)
		}

	default:
		return fmt.Errorf("unknown point type: %s", pointType)
	}

	log.Printf("DNP3Driver: Command executed on outstation %s, point %s: %v", deviceID, metricName, value)
	return nil
}

// ReloadConfig reloads the configuration
func (d *DNP3Driver) ReloadConfig(configPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Load new configuration
	config, devices, err := LoadDNP3Config(configPath)
	if err != nil {
		return fmt.Errorf("failed to load new config: %w", err)
	}

	// Update configuration
	d.config = config
	d.devices = devices
	d.configPath = configPath

	log.Printf("DNP3Driver: Configuration reloaded from %s", configPath)
	return nil
}

// pollOutstation polls a single outstation periodically
func (d *DNP3Driver) pollOutstation(outstation DNP3Outstation) {
	defer d.wg.Done()

	ticker := time.NewTicker(outstation.PollInterval)
	defer ticker.Stop()

	// Perform initial integrity poll
	if err := d.client.IntegrityPoll(outstation.Address); err != nil {
		log.Printf("DNP3Driver: Initial integrity poll failed for outstation %s: %v", 
			outstation.ID, err)
	}

	for {
		select {
		case <-ticker.C:
			metrics := d.readOutstation(outstation)
			if d.dataHandler != nil && len(metrics) > 0 {
				if err := d.dataHandler(outstation.ID, metrics); err != nil {
					log.Printf("DNP3Driver: Error in data handler for outstation %s: %v", 
						outstation.ID, err)
				}
			}
		case <-d.stopChan:
			return
		}
	}
}

// readOutstation reads all points from an outstation
func (d *DNP3Driver) readOutstation(outstation DNP3Outstation) []ports.MetricPayload {
	metrics := make([]ports.MetricPayload, 0)
	timestamp := time.Now()

	// Read binary inputs
	if len(outstation.Points.BinaryInputs) > 0 {
		points := outstation.Points.BinaryInputs
		for _, point := range points {
			// TODO: Batch read when consecutive indices
			values, err := d.client.ReadBinaryInputs(outstation.Address, point.Index, 1)
			if err != nil {
				log.Printf("DNP3Driver: Error reading binary input %s: %v", point.Name, err)
				continue
			}
			
			if len(values) > 0 {
				metrics = append(metrics, ports.MetricPayload{
					Name:      point.Name,
					DataType:  "Boolean",
					Value:     values[0].Value,
					Timestamp: timestamp.UnixMilli(),
				})
			}
		}
	}

	// Read analog inputs
	if len(outstation.Points.AnalogInputs) > 0 {
		points := outstation.Points.AnalogInputs
		for _, point := range points {
			values, err := d.client.ReadAnalogInputs(outstation.Address, point.Index, 1)
			if err != nil {
				log.Printf("DNP3Driver: Error reading analog input %s: %v", point.Name, err)
				continue
			}
			
			if len(values) > 0 {
				value := d.applyScaleOffset(values[0].Value, point.Scale, point.Offset)
				metrics = append(metrics, ports.MetricPayload{
					Name:      point.Name,
					DataType:  point.DataType,
					Value:     value,
					Timestamp: timestamp.UnixMilli(),
				})
			}
		}
	}

	// Read counters
	if len(outstation.Points.Counters) > 0 {
		points := outstation.Points.Counters
		for _, point := range points {
			values, err := d.client.ReadCounters(outstation.Address, point.Index, 1)
			if err != nil {
				log.Printf("DNP3Driver: Error reading counter %s: %v", point.Name, err)
				continue
			}
			
			if len(values) > 0 {
				value := d.applyScaleOffset(values[0].Value, point.Scale, point.Offset)
				metrics = append(metrics, ports.MetricPayload{
					Name:      point.Name,
					DataType:  "UInt32",
					Value:     value,
					Timestamp: timestamp.UnixMilli(),
				})
			}
		}
	}

	return metrics
}

// applyScaleOffset applies scale and offset to a numeric value
func (d *DNP3Driver) applyScaleOffset(value interface{}, scale, offset float64) interface{} {
	if scale == 1.0 && offset == 0.0 {
		return value
	}

	floatVal, err := d.toFloat64(value)
	if err != nil {
		return value // Return original if conversion fails
	}

	return floatVal*scale + offset
}

// toFloat64 converts various numeric types to float64
func (d *DNP3Driver) toFloat64(value interface{}) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int8:
		return float64(v), nil
	case int16:
		return float64(v), nil
	case int32:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case uint:
		return float64(v), nil
	case uint8:
		return float64(v), nil
	case uint16:
		return float64(v), nil
	case uint32:
		return float64(v), nil
	case uint64:
		return float64(v), nil
	case string:
		// Try to parse string as number
		var f float64
		_, err := fmt.Sscanf(strings.TrimSpace(v), "%f", &f)
		return f, err
	default:
		return 0, fmt.Errorf("cannot convert %T to float64", value)
	}
}
