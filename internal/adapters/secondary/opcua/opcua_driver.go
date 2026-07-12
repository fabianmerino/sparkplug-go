package opcua

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"github.com/gopcua/opcua/ua"
)

// OPCUADriver implements the IndustrialDriver interface for OPC-UA protocol
type OPCUADriver struct {
	ports.Sealed
	name        string
	configPath  string
	config      *OPCUAFileConfig
	devices     []ports.DeviceInfo
	client      *OPCUAClient
	dataHandler ports.DataHandler
	mu          sync.RWMutex
	stopChan    chan struct{}
	wg          sync.WaitGroup
}

// NewOPCUADriver creates a new OPC-UA driver
func NewOPCUADriver(configPath string) (ports.IndustrialDriver, error) {
	config, devices, err := LoadOPCUAConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load OPC-UA config: %w", err)
	}

	return &OPCUADriver{
		name:       "OPC-UA Driver",
		configPath: configPath,
		config:     config,
		devices:    devices,
		stopChan:   make(chan struct{}),
	}, nil
}

// Name returns the driver name
func (d *OPCUADriver) Name() string {
	return d.name
}

// Type returns the driver type
func (d *OPCUADriver) Type() string {
	return "opcua"
}

// Init initializes the OPC-UA driver
func (d *OPCUADriver) Init(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Create OPC-UA client
	d.client = NewOPCUAClient(&d.config.Connection)

	// Connect to OPC-UA server
	if err := d.client.Connect(); err != nil {
		return fmt.Errorf("failed to connect to OPC-UA server: %w", err)
	}

	log.Printf("OPCUADriver: Initialized and connected to %s", d.config.Connection.Endpoint)
	return nil
}

// Start begins polling devices
func (d *OPCUADriver) Start() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if !d.client.IsConnected() {
		return fmt.Errorf("OPC-UA client not connected")
	}

	// Start a polling goroutine for each device
	for _, device := range d.config.Devices {
		d.wg.Add(1)
		go d.pollDevice(device)
	}

	log.Printf("OPCUADriver: Started polling %d devices", len(d.config.Devices))
	return nil
}

// Stop stops the driver
func (d *OPCUADriver) Stop() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Signal all goroutines to stop
	close(d.stopChan)

	// Wait for all goroutines to finish
	d.wg.Wait()

	// Disconnect from OPC-UA server
	if d.client != nil {
		if err := d.client.Disconnect(); err != nil {
			log.Printf("OPCUADriver: Error disconnecting: %v", err)
		}
	}

	log.Printf("OPCUADriver: Stopped")
	return nil
}

// IsConnected returns true if connected to OPC-UA server
func (d *OPCUADriver) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.client == nil {
		return false
	}
	return d.client.IsConnected()
}

// GetDevices returns the list of configured devices
func (d *OPCUADriver) GetDevices() []ports.DeviceInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.devices
}

// RegisterDataHandler registers a callback for data updates
func (d *OPCUADriver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandler = handler
}

// RegisterCommandHandler registers a callback for commands (not used in OPC-UA)
func (d *OPCUADriver) RegisterCommandHandler(handler ports.CommandHandler) {
	// OPC-UA doesn't need command handler - commands are executed directly
}

// ExecuteCommand executes a write command to a node
func (d *OPCUADriver) ExecuteCommand(deviceID, metricName string, value any) error {
	d.mu.RLock()
	defer d.mu.RUnlock()

	// Find device
	var device *OPCUADevice
	for _, dev := range d.config.Devices {
		if dev.ID == deviceID {
			device = &dev
			break
		}
	}
	if device == nil {
		return fmt.Errorf("device %s not found", deviceID)
	}

	// Find node
	var node *OPCUANode
	for _, n := range device.Nodes {
		if n.Name == metricName {
			node = &n
			break
		}
	}
	if node == nil {
		return fmt.Errorf("node %s not found in device %s", metricName, deviceID)
	}

	if !node.Writable {
		return fmt.Errorf("node %s is not writable", metricName)
	}

	// Parse node ID
	nodeID, err := d.client.ParseNodeID(node.NodeID, device.Namespace)
	if err != nil {
		return fmt.Errorf("failed to parse node ID: %w", err)
	}

	// Convert value to OPC-UA variant
	variant, err := d.valueToVariant(value, node.DataType)
	if err != nil {
		return fmt.Errorf("failed to convert value: %w", err)
	}

	// Write to OPC-UA server
	if err := d.client.WriteNode(nodeID, variant); err != nil {
		return fmt.Errorf("failed to write node: %w", err)
	}

	log.Printf("OPCUADriver: Command executed on device %s, node %s: %v", deviceID, metricName, value)
	return nil
}

// ReloadConfig reloads the configuration
func (d *OPCUADriver) ReloadConfig(configPath string) error {
	d.mu.Lock()
	defer d.mu.Unlock()

	// Load new configuration
	config, devices, err := LoadOPCUAConfig(configPath)
	if err != nil {
		return fmt.Errorf("failed to load new config: %w", err)
	}

	// Update configuration
	d.config = config
	d.devices = devices
	d.configPath = configPath

	log.Printf("OPCUADriver: Configuration reloaded from %s", configPath)
	return nil
}

// pollDevice polls a single device periodically
func (d *OPCUADriver) pollDevice(device OPCUADevice) {
	defer d.wg.Done()

	ticker := time.NewTicker(device.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			metrics := d.readDevice(device)
			if d.dataHandler != nil && len(metrics) > 0 {
				if err := d.dataHandler(device.ID, metrics); err != nil {
					log.Printf("OPCUADriver: Error in data handler for device %s: %v", device.ID, err)
				}
			}
		case <-d.stopChan:
			return
		}
	}
}

// readDevice reads all nodes from a device
func (d *OPCUADriver) readDevice(device OPCUADevice) []ports.MetricPayload {
	// Build list of node IDs to read
	nodeIDs := make([]*ua.NodeID, 0, len(device.Nodes))
	nodeMap := make(map[int]*OPCUANode)

	for i := range device.Nodes {
		node := &device.Nodes[i]
		nodeID, err := d.client.ParseNodeID(node.NodeID, device.Namespace)
		if err != nil {
			log.Printf("OPCUADriver: Error parsing node ID %s: %v", node.NodeID, err)
			continue
		}
		nodeIDs = append(nodeIDs, nodeID)
		nodeMap[len(nodeIDs)-1] = node
	}

	if len(nodeIDs) == 0 {
		return nil
	}

	// Read all nodes in a single request
	results, err := d.client.ReadNodes(nodeIDs)
	if err != nil {
		log.Printf("OPCUADriver: Error reading nodes from device %s: %v", device.ID, err)
		return nil
	}

	// Convert results to metrics
	metrics := make([]ports.MetricPayload, 0, len(results))
	timestamp := time.Now()

	for i, result := range results {
		node, ok := nodeMap[i]
		if !ok {
			continue
		}

		if result.Status != ua.StatusOK {
			log.Printf("OPCUADriver: Error reading node %s: %v", node.Name, result.Status)
			continue
		}

		value, err := d.variantToValue(result.Value, node.DataType)
		if err != nil {
			log.Printf("OPCUADriver: Error converting node %s value: %v", node.Name, err)
			continue
		}

		// Apply scale and offset if configured
		if node.Scale != 0 || node.Offset != 0 {
			if numValue, ok := value.(float64); ok {
				value = numValue*node.Scale + node.Offset
			}
		}

		// Get timestamp from DataValue if available
		if !result.SourceTimestamp.IsZero() {
			timestamp = result.SourceTimestamp
		}

		metrics = append(metrics, ports.MetricPayload{
			Name:      node.Name,
			DataType:  string(convertOPCUADataType(node.DataType)),
			Value:     value,
			Timestamp: timestamp.UnixMilli(),
		})
	}

	return metrics
}

// variantToValue converts OPC-UA variant to Go value
func (d *OPCUADriver) variantToValue(variant *ua.Variant, dataType string) (any, error) {
	if variant == nil {
		return nil, fmt.Errorf("variant is nil")
	}

	switch dataType {
	case "Boolean":
		if v, ok := variant.Value().(bool); ok {
			return v, nil
		}
	case "Int8":
		if v, ok := variant.Value().(int8); ok {
			return v, nil
		}
	case "Uint8":
		if v, ok := variant.Value().(uint8); ok {
			return v, nil
		}
	case "Int16":
		if v, ok := variant.Value().(int16); ok {
			return v, nil
		}
	case "Uint16":
		if v, ok := variant.Value().(uint16); ok {
			return v, nil
		}
	case "Int32":
		if v, ok := variant.Value().(int32); ok {
			return v, nil
		}
	case "Uint32":
		if v, ok := variant.Value().(uint32); ok {
			return v, nil
		}
	case "Int64":
		if v, ok := variant.Value().(int64); ok {
			return v, nil
		}
	case "Uint64":
		if v, ok := variant.Value().(uint64); ok {
			return v, nil
		}
	case "Float":
		if v, ok := variant.Value().(float32); ok {
			return v, nil
		}
	case "Double":
		if v, ok := variant.Value().(float64); ok {
			return v, nil
		}
	case "String":
		if v, ok := variant.Value().(string); ok {
			return v, nil
		}
	case "DateTime":
		if v, ok := variant.Value().(time.Time); ok {
			return v.Format(time.RFC3339), nil
		}
	case "ByteString":
		if v, ok := variant.Value().([]byte); ok {
			return v, nil
		}
	}

	// Try conversion for numeric types
	return d.convertNumericValue(variant.Value(), dataType)
}

// convertNumericValue attempts to convert numeric types
func (d *OPCUADriver) convertNumericValue(value any, dataType string) (any, error) {
	// Convert to float64 first
	var floatVal float64
	switch v := value.(type) {
	case int8:
		floatVal = float64(v)
	case uint8:
		floatVal = float64(v)
	case int16:
		floatVal = float64(v)
	case uint16:
		floatVal = float64(v)
	case int32:
		floatVal = float64(v)
	case uint32:
		floatVal = float64(v)
	case int64:
		floatVal = float64(v)
	case uint64:
		floatVal = float64(v)
	case float32:
		floatVal = float64(v)
	case float64:
		floatVal = v
	default:
		return nil, fmt.Errorf("cannot convert %T to numeric value", value)
	}

	// Convert to target type
	switch dataType {
	case "Int8":
		return int8(floatVal), nil
	case "Uint8":
		return uint8(floatVal), nil
	case "Int16":
		return int16(floatVal), nil
	case "Uint16":
		return uint16(floatVal), nil
	case "Int32":
		return int32(floatVal), nil
	case "Uint32":
		return uint32(floatVal), nil
	case "Int64":
		return int64(floatVal), nil
	case "Uint64":
		return uint64(floatVal), nil
	case "Float":
		return float32(floatVal), nil
	case "Double":
		return floatVal, nil
	default:
		return floatVal, nil
	}
}

// valueToVariant converts Go value to OPC-UA variant
func (d *OPCUADriver) valueToVariant(value any, dataType string) (*ua.Variant, error) {
	switch dataType {
	case "Boolean":
		if v, ok := value.(bool); ok {
			return ua.NewVariant(v)
		}
	case "Int8":
		v := d.toInt8(value)
		return ua.NewVariant(v)
	case "Uint8":
		v := d.toUint8(value)
		return ua.NewVariant(v)
	case "Int16":
		v := d.toInt16(value)
		return ua.NewVariant(v)
	case "Uint16":
		v := d.toUint16(value)
		return ua.NewVariant(v)
	case "Int32":
		v := d.toInt32(value)
		return ua.NewVariant(v)
	case "Uint32":
		v := d.toUint32(value)
		return ua.NewVariant(v)
	case "Int64":
		v := d.toInt64(value)
		return ua.NewVariant(v)
	case "Uint64":
		v := d.toUint64(value)
		return ua.NewVariant(v)
	case "Float":
		v := d.toFloat32(value)
		return ua.NewVariant(v)
	case "Double":
		v := d.toFloat64(value)
		return ua.NewVariant(v)
	case "String":
		if v, ok := value.(string); ok {
			return ua.NewVariant(v)
		}
	case "ByteString":
		if v, ok := value.([]byte); ok {
			return ua.NewVariant(v)
		}
	}

	return nil, fmt.Errorf("unsupported data type or value: %s, %T", dataType, value)
}

// Helper functions for type conversion
func (d *OPCUADriver) toInt8(value any) int8 {
	switch v := value.(type) {
	case int8:
		return v
	case int:
		return int8(v)
	case int16:
		return int8(v)
	case int32:
		return int8(v)
	case int64:
		return int8(v)
	case uint8:
		return int8(v)
	case uint16:
		return int8(v)
	case uint32:
		return int8(v)
	case uint64:
		return int8(v)
	case float32:
		return int8(v)
	case float64:
		return int8(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toUint8(value any) uint8 {
	switch v := value.(type) {
	case uint8:
		return v
	case uint:
		return uint8(v)
	case uint16:
		return uint8(v)
	case uint32:
		return uint8(v)
	case uint64:
		return uint8(v)
	case int8:
		return uint8(v)
	case int16:
		return uint8(v)
	case int32:
		return uint8(v)
	case int64:
		return uint8(v)
	case float32:
		return uint8(v)
	case float64:
		return uint8(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toInt16(value any) int16 {
	switch v := value.(type) {
	case int16:
		return v
	case int:
		return int16(v)
	case int8:
		return int16(v)
	case int32:
		return int16(v)
	case int64:
		return int16(v)
	case uint8:
		return int16(v)
	case uint16:
		return int16(v)
	case uint32:
		return int16(v)
	case uint64:
		return int16(v)
	case float32:
		return int16(v)
	case float64:
		return int16(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toUint16(value any) uint16 {
	switch v := value.(type) {
	case uint16:
		return v
	case uint:
		return uint16(v)
	case uint8:
		return uint16(v)
	case uint32:
		return uint16(v)
	case uint64:
		return uint16(v)
	case int8:
		return uint16(v)
	case int16:
		return uint16(v)
	case int32:
		return uint16(v)
	case int64:
		return uint16(v)
	case float32:
		return uint16(v)
	case float64:
		return uint16(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toInt32(value any) int32 {
	switch v := value.(type) {
	case int32:
		return v
	case int:
		return int32(v)
	case int8:
		return int32(v)
	case int16:
		return int32(v)
	case int64:
		return int32(v)
	case uint8:
		return int32(v)
	case uint16:
		return int32(v)
	case uint32:
		return int32(v)
	case uint64:
		return int32(v)
	case float32:
		return int32(v)
	case float64:
		return int32(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toUint32(value any) uint32 {
	switch v := value.(type) {
	case uint32:
		return v
	case uint:
		return uint32(v)
	case uint8:
		return uint32(v)
	case uint16:
		return uint32(v)
	case uint64:
		return uint32(v)
	case int8:
		return uint32(v)
	case int16:
		return uint32(v)
	case int32:
		return uint32(v)
	case int64:
		return uint32(v)
	case float32:
		return uint32(v)
	case float64:
		return uint32(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toInt64(value any) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case int8:
		return int64(v)
	case int16:
		return int64(v)
	case int32:
		return int64(v)
	case uint8:
		return int64(v)
	case uint16:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	case float32:
		return int64(v)
	case float64:
		return int64(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toUint64(value any) uint64 {
	switch v := value.(type) {
	case uint64:
		return v
	case uint:
		return uint64(v)
	case uint8:
		return uint64(v)
	case uint16:
		return uint64(v)
	case uint32:
		return uint64(v)
	case int8:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case int16:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case int32:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case int64:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case float32:
		if v < 0 {
			return 0
		}
		return uint64(v)
	case float64:
		if v < 0 {
			return 0
		}
		return uint64(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toFloat32(value any) float32 {
	switch v := value.(type) {
	case float32:
		return v
	case float64:
		return float32(v)
	case int8:
		return float32(v)
	case int16:
		return float32(v)
	case int32:
		return float32(v)
	case int64:
		return float32(v)
	case uint8:
		return float32(v)
	case uint16:
		return float32(v)
	case uint32:
		return float32(v)
	case uint64:
		return float32(v)
	default:
		return 0
	}
}

func (d *OPCUADriver) toFloat64(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int8:
		return float64(v)
	case int16:
		return float64(v)
	case int32:
		return float64(v)
	case int64:
		return float64(v)
	case uint8:
		return float64(v)
	case uint16:
		return float64(v)
	case uint32:
		return float64(v)
	case uint64:
		return float64(v)
	default:
		return 0
	}
}
