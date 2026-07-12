//go:build windows
// +build windows

package opcda

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

// OPCDADriver implements the IndustrialDriver interface for OPC-DA protocol
type OPCDADriver struct {
	ports.Sealed
	name        string
	configPath  string
	config      *OPCDAFileConfig
	devices     []ports.DeviceInfo
	client      *OPCDAClient
	dataHandler ports.DataHandler
	mu          sync.RWMutex
	stopChan    chan struct{}
	wg          sync.WaitGroup
}

// NewOPCDADriver creates a new OPC-DA driver
func NewOPCDADriver(configPath string) (ports.IndustrialDriver, error) {
	config, devices, err := LoadOPCDAConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load OPC-DA config: %w", err)
	}

	return &OPCDADriver{
		name:       "OPC-DA Driver",
		configPath: configPath,
		config:     config,
		devices:    devices,
		stopChan:   make(chan struct{}),
	}, nil
}

// Name returns the driver name
func (d *OPCDADriver) Name() string {
	return d.name
}

// Type returns the driver type
func (d *OPCDADriver) Type() string {
	return "opcda"
}

// Init initializes the OPC-DA driver
func (d *OPCDADriver) Init(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Create OPC-DA client
	d.client = NewOPCDAClient(d.config)

	// Connect to OPC-DA server
	if err := d.client.Connect(); err != nil {
		return fmt.Errorf("failed to connect to OPC-DA server: %w", err)
	}

	log.Printf("OPCDADriver: Initialized with %d groups", len(d.config.Groups))
	return nil
}

// Start begins processing data changes from OPC-DA server
func (d *OPCDADriver) Start() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.client == nil {
		return fmt.Errorf("client not initialized")
	}

	// Start goroutine to process data changes
	d.wg.Add(1)
	go d.processDataChanges()

	log.Printf("OPCDADriver: Started processing data changes from %d groups", len(d.config.Groups))
	return nil
}

// Stop stops the driver
func (d *OPCDADriver) Stop() error {
	d.mu.Lock()
	close(d.stopChan)
	d.mu.Unlock()

	// Wait for goroutines to finish
	d.wg.Wait()

	// Disconnect from OPC-DA server
	if d.client != nil {
		d.client.Disconnect()
	}

	log.Printf("OPCDADriver: Stopped")
	return nil
}

// processDataChanges processes data change events from the OPC-DA client
func (d *OPCDADriver) processDataChanges() {
	defer d.wg.Done()

	dataChan := d.client.GetDataChannel()

	for {
		select {
		case <-d.stopChan:
			return
		case event := <-dataChan:
			if event == nil {
				continue
			}

			// Find the device (group) info
			var deviceInfo *ports.DeviceInfo
			for i := range d.devices {
				if d.devices[i].ID == event.GroupID {
					deviceInfo = &d.devices[i]
					break
				}
			}

			if deviceInfo == nil {
				log.Printf("OPCDADriver: Unknown group ID: %s", event.GroupID)
				continue
			}

			// Convert to metric payload
			metrics := d.convertEventToMetrics(event, deviceInfo)

			// Send to data handler if registered
			d.mu.RLock()
			handler := d.dataHandler
			d.mu.RUnlock()

			if handler != nil && len(metrics) > 0 {
				if err := handler(event.GroupID, metrics); err != nil {
					log.Printf("OPCDADriver: Error handling data for group %s: %v", event.GroupID, err)
				}
			}
		}
	}
}

// convertEventToMetrics converts an OPC-DA data change event to metrics
func (d *OPCDADriver) convertEventToMetrics(event *DataChangeEvent, deviceInfo *ports.DeviceInfo) []ports.MetricPayload {
	metrics := make([]ports.MetricPayload, 0, 1)

	// Find the tag configuration
	var tagConfig *OPCDATag
	for _, group := range d.config.Groups {
		if group.ID == event.GroupID {
			for i := range group.Tags {
				if group.Tags[i].Name == event.Tag {
					tagConfig = &group.Tags[i]
					break
				}
			}
			break
		}
	}

	if tagConfig == nil {
		log.Printf("OPCDADriver: Tag config not found for %s in group %s", event.Tag, event.GroupID)
		return metrics
	}

	// Create metric payload
	metric := ports.MetricPayload{
		Name:      event.Tag,
		Value:     event.Value,
		Timestamp: event.Timestamp.Unix(),
		DataType:  d.mapOPCDADataType(tagConfig.DataType, event.Value),
	}

	metrics = append(metrics, metric)
	return metrics
}

// mapOPCDADataType maps OPC-DA data types to Sparkplug data types
func (d *OPCDADriver) mapOPCDADataType(configType string, value interface{}) string {
	// If config specifies type, use it and map to Sparkplug types
	switch configType {
	case "boolean":
		return "Boolean"
	case "int8":
		return "Int8"
	case "int16":
		return "Int16"
	case "int32":
		return "Int32"
	case "int64":
		return "Int64"
	case "uint8":
		return "UInt8"
	case "uint16":
		return "UInt16"
	case "uint32":
		return "UInt32"
	case "uint64":
		return "UInt64"
	case "float32":
		return "Float"
	case "float64", "double":
		return "Double"
	case "string":
		return "String"
	case "datetime":
		return "Int64" // Timestamps as Unix milliseconds
	}

	// Otherwise, infer from value type
	switch value.(type) {
	case bool:
		return "Boolean"
	case int8:
		return "Int8"
	case int16:
		return "Int16"
	case int32, int:
		return "Int32"
	case int64:
		return "Int64"
	case uint8:
		return "UInt8"
	case uint16:
		return "UInt16"
	case uint32, uint:
		return "UInt32"
	case uint64:
		return "UInt64"
	case float32:
		return "Float"
	case float64:
		return "Double"
	case string:
		return "String"
	case time.Time:
		return "Int64"
	default:
		return "String"
	}
}

// GetDevices returns the list of devices (groups)
func (d *OPCDADriver) GetDevices() []ports.DeviceInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.devices
}

// RegisterDataHandler registers the data handler for processing metrics
func (d *OPCDADriver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandler = handler
}

// RegisterCommandHandler registers the command handler (not used in push-based OPC-DA)
func (d *OPCDADriver) RegisterCommandHandler(handler ports.CommandHandler) {
	// OPC-DA driver doesn't use command handler - commands are executed directly
	log.Printf("OPCDADriver: RegisterCommandHandler called (not used for OPC-DA)")
}

// IsConnected returns whether the driver is connected to the OPC-DA server
func (d *OPCDADriver) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.client != nil && d.client.IsConnected()
}

// ExecuteCommand executes a command on an OPC-DA tag
func (d *OPCDADriver) ExecuteCommand(deviceID string, metricName string, value interface{}) error {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.client == nil {
		return fmt.Errorf("client not initialized")
	}

	// Find the group
	var group *OPCDAGroup
	for _, g := range d.config.Groups {
		if g.ID == deviceID {
			group = &g
			break
		}
	}
	if group == nil {
		return fmt.Errorf("group %s not found", deviceID)
	}

	// Find the tag
	var tag *OPCDATag
	for i := range group.Tags {
		if group.Tags[i].Name == metricName {
			tag = &group.Tags[i]
			break
		}
	}
	if tag == nil {
		return fmt.Errorf("tag %s not found in group %s", metricName, deviceID)
	}

	if !tag.Writable {
		return fmt.Errorf("tag %s is not writable", metricName)
	}

	// Write the value
	if err := d.client.WriteTag(deviceID, metricName, value); err != nil {
		return fmt.Errorf("failed to write tag: %w", err)
	}

	log.Printf("OPCDADriver: Command executed on group %s, tag %s: %v", deviceID, metricName, value)
	return nil
}

// ReloadConfig reloads the configuration
func (d *OPCDADriver) ReloadConfig(configPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Load new configuration
	config, devices, err := LoadOPCDAConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load new config: %w", err)
	}

	// Update configuration
	d.configPath = configPath
	d.config = config
	d.devices = devices

	log.Printf("OPCDADriver: Configuration reloaded from %s", configPath)
	return nil
}

// GetStatus returns the current status of the driver
func (d *OPCDADriver) GetStatus() map[string]interface{} {
	d.mu.RLock()
	defer d.mu.RUnlock()

	status := map[string]interface{}{
		"name":      d.name,
		"type":      "opcda",
		"connected": d.client != nil && d.client.IsConnected(),
		"server": map[string]interface{}{
			"host":    d.config.Server.Host,
			"prog_id": d.config.Server.ProgID,
		},
		"groups_count": len(d.config.Groups),
	}

	// Add group information
	groups := make([]map[string]interface{}, 0, len(d.config.Groups))
	for _, group := range d.config.Groups {
		groupInfo := map[string]interface{}{
			"id":          group.ID,
			"name":        group.Name,
			"update_rate": group.UpdateRate,
			"tags_count":  len(group.Tags),
		}
		groups = append(groups, groupInfo)
	}
	status["groups"] = groups

	return status
}
