package dnp3

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// pointCategory groups DNP3 object groups into the categories used by the
// YAML configuration.
type pointCategory uint8

const (
	categoryUnknown pointCategory = iota
	categoryBinaryInput
	categoryBinaryOutput
	categoryAnalogInput
	categoryAnalogOutput
	categoryCounter
)

// categoryOfGroup maps a DNP3 object group to its point category.
func categoryOfGroup(group uint8) pointCategory {
	switch group {
	case GroupBinaryInput, GroupBinaryInputEvent, GroupDoubleBinaryInput, 4:
		return categoryBinaryInput
	case GroupBinaryOutput, 11:
		return categoryBinaryOutput
	case GroupCounter, GroupFrozenCounter, GroupCounterEvent, 23:
		return categoryCounter
	case GroupAnalogInput, GroupFrozenAnalogInput, GroupAnalogInputEvent, 33:
		return categoryAnalogInput
	case GroupAnalogOutputStatus, 42:
		return categoryAnalogOutput
	}
	return categoryUnknown
}

type pointKey struct {
	category pointCategory
	index    uint16
}

// DNP3Driver implements the IndustrialDriver interface for DNP3 protocol
type DNP3Driver struct {
	ports.Sealed
	name        string
	configPath  string
	config      *DNP3FileConfig
	devices     []ports.DeviceInfo
	client      *DNP3Client
	dataHandler ports.DataHandler
	mu          sync.RWMutex
	stopChan    chan struct{}
	wg          sync.WaitGroup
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

	d.client = NewDNP3Client(&d.config.Connection, d.config.Master.Address)
	d.client.SetResponseTimeout(d.config.Master.ResponseTimeout)

	if err := d.client.Connect(); err != nil {
		return fmt.Errorf("failed to connect to DNP3: %w", err)
	}

	for _, outstation := range d.config.Outstations {
		d.client.RegisterOutstation(outstation.Address)

		if d.config.Master.EnableUnsolicited {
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
	outstation := d.findOutstation(deviceID)
	client := d.client
	d.mu.RUnlock()

	if outstation == nil {
		return fmt.Errorf("outstation %s not found", deviceID)
	}
	if client == nil || !client.IsConnected() {
		return fmt.Errorf("DNP3 client not connected")
	}

	for _, p := range outstation.Points.BinaryOutputs {
		if p.Name == metricName && p.Writable {
			boolVal, err := toBool(value)
			if err != nil {
				return fmt.Errorf("invalid value for binary output %s: %w", metricName, err)
			}
			return client.WriteBinaryOutput(outstation.Address, p.Index, boolVal)
		}
	}

	for _, p := range outstation.Points.AnalogOutputs {
		if p.Name == metricName && p.Writable {
			floatVal, err := toFloat64(value)
			if err != nil {
				return fmt.Errorf("invalid value for analog output %s: %w", metricName, err)
			}
			// Reverse scale/offset so the outstation receives raw units.
			if p.Scale != 0 {
				floatVal = (floatVal - p.Offset) / p.Scale
			}
			return client.WriteAnalogOutput(outstation.Address, p.Index, floatVal)
		}
	}

	return fmt.Errorf("writable point %s not found in outstation %s", metricName, deviceID)
}

func (d *DNP3Driver) findOutstation(deviceID string) *DNP3Outstation {
	for i := range d.config.Outstations {
		if d.config.Outstations[i].ID == deviceID {
			return &d.config.Outstations[i]
		}
	}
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

	poll := func() {
		if !d.client.IsConnected() {
			log.Printf("DNP3Driver: channel down, attempting reconnect...")
			if err := d.client.Reconnect(); err != nil {
				log.Printf("DNP3Driver: reconnect failed: %v", err)
				return
			}
		}

		metrics, err := d.readOutstation(outstation)
		if err != nil {
			log.Printf("DNP3Driver: poll of outstation %s failed: %v", outstation.ID, err)
			return
		}

		d.mu.RLock()
		handler := d.dataHandler
		d.mu.RUnlock()

		if handler != nil && len(metrics) > 0 {
			if err := handler(outstation.ID, metrics); err != nil {
				log.Printf("DNP3Driver: Error in data handler for outstation %s: %v",
					outstation.ID, err)
			}
		}
	}

	poll() // initial poll without waiting a full interval

	for {
		select {
		case <-ticker.C:
			poll()
		case <-d.stopChan:
			return
		}
	}
}

// readOutstation performs an integrity poll and maps the returned points to
// the metrics configured for this outstation.
func (d *DNP3Driver) readOutstation(outstation DNP3Outstation) ([]ports.MetricPayload, error) {
	points, err := d.client.IntegrityPoll(outstation.Address)
	if err != nil {
		return nil, err
	}

	// Index points by (category, index); later objects (events) override
	// earlier static values so the freshest value wins.
	byKey := make(map[pointKey]PointValue, len(points))
	for _, pv := range points {
		category := categoryOfGroup(pv.Group)
		if category == categoryUnknown {
			continue
		}
		byKey[pointKey{category, pv.Index}] = pv
	}

	metrics := make([]ports.MetricPayload, 0, len(byKey))

	appendBinary := func(configured []DNP3Point, category pointCategory) {
		for _, cp := range configured {
			pv, ok := byKey[pointKey{category, cp.Index}]
			if !ok {
				continue
			}
			boolVal, err := toBool(pv.Value)
			if err != nil {
				log.Printf("DNP3Driver: unexpected value type for %s: %v", cp.Name, err)
				continue
			}
			metrics = append(metrics, ports.MetricPayload{
				Name:      cp.Name,
				Value:     boolVal,
				DataType:  "Boolean",
				Timestamp: pv.Timestamp.UnixMilli(),
			})
		}
	}

	appendNumeric := func(configured []DNP3Point, category pointCategory, typeOf func(DNP3Point) string) {
		for _, cp := range configured {
			pv, ok := byKey[pointKey{category, cp.Index}]
			if !ok {
				continue
			}
			floatVal, err := toFloat64(pv.Value)
			if err != nil {
				log.Printf("DNP3Driver: unexpected value type for %s: %v", cp.Name, err)
				continue
			}
			floatVal = floatVal*cp.Scale + cp.Offset

			dataType := typeOf(cp)

			metrics = append(metrics, ports.MetricPayload{
				Name:      cp.Name,
				Value:     floatVal,
				DataType:  dataType,
				Timestamp: pv.Timestamp.UnixMilli(),
			})
		}
	}

	appendBinary(outstation.Points.BinaryInputs, categoryBinaryInput)
	appendBinary(outstation.Points.BinaryOutputs, categoryBinaryOutput)
	analogType := func(p DNP3Point) string {
		if p.DataType == "" {
			return "Float"
		}
		return p.DataType
	}
	appendNumeric(outstation.Points.AnalogInputs, categoryAnalogInput, analogType)
	appendNumeric(outstation.Points.AnalogOutputs, categoryAnalogOutput, analogType)
	appendNumeric(outstation.Points.Counters, categoryCounter, counterDataType)

	return metrics, nil
}

// toBool converts point values to bool
func toBool(value interface{}) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true") || strings.TrimSpace(v) == "1", nil
	default:
		f, err := toFloat64(value)
		if err != nil {
			return false, fmt.Errorf("cannot convert %T to bool", value)
		}
		return f != 0, nil
	}
}

// toFloat64 converts various numeric types to float64
func toFloat64(value interface{}) (float64, error) {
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
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case string:
		var f float64
		_, err := fmt.Sscanf(strings.TrimSpace(v), "%f", &f)
		return f, err
	default:
		return 0, fmt.Errorf("cannot convert %T to float64", value)
	}
}
