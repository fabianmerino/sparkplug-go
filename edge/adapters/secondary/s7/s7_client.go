package s7

import (
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robinson/gos7"
)

// DataChangeEvent represents a data change event from S7 PLC
type DataChangeEvent struct {
	DeviceID  string
	TagName   string
	Value     interface{}
	DataType  string
	Timestamp time.Time
}

// S7Client handles communication with Siemens S7 PLC
type S7Client struct {
	config       S7Config
	client       gos7.Client
	handler      *gos7.TCPClientHandler
	connected    bool
	dataChangeCh chan DataChangeEvent
	stopCh       chan struct{}
	wg           sync.WaitGroup
	mu           sync.RWMutex
	lastValues   map[string]interface{} // Store last values for change detection
}

// NewS7Client creates a new S7 client
func NewS7Client(config S7Config) *S7Client {
	return &S7Client{
		config:       config,
		dataChangeCh: make(chan DataChangeEvent, 1000),
		stopCh:       make(chan struct{}),
		lastValues:   make(map[string]interface{}),
	}
}

// Connect establishes connection to the S7 PLC
func (c *S7Client) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Create TCP handler
	c.handler = gos7.NewTCPClientHandler(c.config.PLC.IP, c.config.PLC.Rack, c.config.PLC.Slot)
	c.handler.Timeout = 5 * time.Second
	c.handler.IdleTimeout = 5 * time.Second

	// Connect to PLC
	if err := c.handler.Connect(); err != nil {
		return fmt.Errorf("failed to connect to PLC at %s: %w", c.config.PLC.IP, err)
	}

	// Create S7 client
	c.client = gos7.NewClient(c.handler)

	c.connected = true
	log.Printf("S7Client: Connected to %s PLC at %s (Rack: %d, Slot: %d)",
		c.config.PLC.Type, c.config.PLC.IP, c.config.PLC.Rack, c.config.PLC.Slot)

	return nil
}

// Disconnect closes the connection to the PLC
func (c *S7Client) Disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.connected {
		return nil
	}

	close(c.stopCh)
	c.wg.Wait()

	if c.handler != nil {
		c.handler.Close()
	}

	c.connected = false
	log.Println("S7Client: Disconnected from PLC")
	return nil
}

// StartPolling starts the polling loop
func (c *S7Client) StartPolling() {
	c.wg.Add(1)
	go c.pollingLoop()
}

// pollingLoop polls all configured tags
func (c *S7Client) pollingLoop() {
	defer c.wg.Done()

	pollInterval := time.Duration(c.config.PLC.PollInterval) * time.Millisecond
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	log.Printf("S7Client: Started polling with interval %dms", c.config.PLC.PollInterval)

	for {
		select {
		case <-c.stopCh:
			return
		case <-ticker.C:
			c.pollAllTags()
		}
	}
}

// pollAllTags reads all configured tags
func (c *S7Client) pollAllTags() {
	deviceID := c.config.PLC.Name

	// Poll Data Blocks
	for _, db := range c.config.DataBlocks {
		value, err := c.readDB(db)
		if err != nil {
			log.Printf("S7Client: Error reading DB%d.%s: %v", db.DBNumber, db.Name, err)
			continue
		}

		// Check if value changed
		key := fmt.Sprintf("DB%d.%s", db.DBNumber, db.Name)
		if c.hasValueChanged(key, value) {
			c.dataChangeCh <- DataChangeEvent{
				DeviceID:  deviceID,
				TagName:   db.Name,
				Value:     value,
				DataType:  db.DataType,
				Timestamp: time.Now(),
			}
		}
	}

	// Poll Inputs
	for _, input := range c.config.Inputs {
		value, err := c.readIO(input.Address, input.DataType)
		if err != nil {
			log.Printf("S7Client: Error reading input %s: %v", input.Address, err)
			continue
		}

		if c.hasValueChanged(input.Address, value) {
			c.dataChangeCh <- DataChangeEvent{
				DeviceID:  deviceID,
				TagName:   input.Name,
				Value:     value,
				DataType:  input.DataType,
				Timestamp: time.Now(),
			}
		}
	}

	// Poll Outputs
	for _, output := range c.config.Outputs {
		value, err := c.readIO(output.Address, output.DataType)
		if err != nil {
			log.Printf("S7Client: Error reading output %s: %v", output.Address, err)
			continue
		}

		if c.hasValueChanged(output.Address, value) {
			c.dataChangeCh <- DataChangeEvent{
				DeviceID:  deviceID,
				TagName:   output.Name,
				Value:     value,
				DataType:  output.DataType,
				Timestamp: time.Now(),
			}
		}
	}

	// Poll Markers
	for _, marker := range c.config.Markers {
		value, err := c.readMarker(marker.Address, marker.DataType)
		if err != nil {
			log.Printf("S7Client: Error reading marker %s: %v", marker.Address, err)
			continue
		}

		if c.hasValueChanged(marker.Address, value) {
			c.dataChangeCh <- DataChangeEvent{
				DeviceID:  deviceID,
				TagName:   marker.Name,
				Value:     value,
				DataType:  marker.DataType,
				Timestamp: time.Now(),
			}
		}
	}
}

// readDB reads a value from a Data Block
func (c *S7Client) readDB(db S7DB) (interface{}, error) {
	buffer := make([]byte, c.getDataTypeSize(db.DataType, db.Length))
	err := c.client.AGReadDB(db.DBNumber, db.Offset, len(buffer), buffer)
	if err != nil {
		return nil, err
	}

	return c.parseValue(buffer, db.DataType)
}

// readIO reads an Input or Output
func (c *S7Client) readIO(address string, dataType string) (interface{}, error) {
	addr, err := parseS7Address(address)
	if err != nil {
		return nil, err
	}

	buffer := make([]byte, c.readSizeFor(addr, dataType))
	if err := c.readArea(addr.Area, addr.Start, buffer); err != nil {
		return nil, err
	}

	if dataType == "bool" && addr.IsBit {
		return (buffer[0] & (1 << addr.Bit)) != 0, nil
	}

	return c.parseValue(buffer, dataType)
}

// readMarker reads a Marker memory
func (c *S7Client) readMarker(address string, dataType string) (interface{}, error) {
	addr, err := parseS7Address(address)
	if err != nil {
		return nil, err
	}

	buffer := make([]byte, c.readSizeFor(addr, dataType))
	if err := c.client.AGReadMB(addr.Start, len(buffer), buffer); err != nil {
		return nil, err
	}

	if dataType == "bool" && addr.IsBit {
		return (buffer[0] & (1 << addr.Bit)) != 0, nil
	}

	return c.parseValue(buffer, dataType)
}

// readSizeFor picks the number of bytes to read: enough for the configured
// data type, never less than the width implied by the address.
func (c *S7Client) readSizeFor(addr s7Address, dataType string) int {
	size := c.getDataTypeSize(dataType, 0)
	if size < addr.Width {
		size = addr.Width
	}
	return size
}

// readArea reads from the inputs or outputs process image.
func (c *S7Client) readArea(area, start int, buffer []byte) error {
	if area == areaInputs {
		return c.client.AGReadEB(start, len(buffer), buffer)
	}
	return c.client.AGReadAB(start, len(buffer), buffer)
}

// writeArea writes to the inputs, outputs or markers area.
func (c *S7Client) writeArea(area, start int, buffer []byte) error {
	switch area {
	case areaInputs:
		return c.client.AGWriteEB(start, len(buffer), buffer)
	case areaOutputs:
		return c.client.AGWriteAB(start, len(buffer), buffer)
	default:
		return c.client.AGWriteMB(start, len(buffer), buffer)
	}
}

// WriteIO writes a value to an Input/Output address (e.g. "Q0.1", "QW10").
func (c *S7Client) WriteIO(address string, value interface{}, dataType string) error {
	return c.writeAbsolute(address, value, dataType)
}

// WriteMarker writes a value to a Marker address (e.g. "M0.0", "MW20").
func (c *S7Client) WriteMarker(address string, value interface{}, dataType string) error {
	return c.writeAbsolute(address, value, dataType)
}

// writeAbsolute writes to any absolute address. Bit writes perform a
// read-modify-write of the containing byte.
func (c *S7Client) writeAbsolute(address string, value interface{}, dataType string) error {
	addr, err := parseS7Address(address)
	if err != nil {
		return err
	}

	if addr.IsBit && dataType == "bool" {
		boolVal, err := coerceBool(value)
		if err != nil {
			return fmt.Errorf("invalid value for bit address %s: %w", address, err)
		}

		buffer := make([]byte, 1)
		if addr.Area == areaMarkers {
			err = c.client.AGReadMB(addr.Start, 1, buffer)
		} else {
			err = c.readArea(addr.Area, addr.Start, buffer)
		}
		if err != nil {
			return fmt.Errorf("read-modify-write read failed for %s: %w", address, err)
		}

		if boolVal {
			buffer[0] |= 1 << addr.Bit
		} else {
			buffer[0] &^= 1 << addr.Bit
		}

		return c.writeArea(addr.Area, addr.Start, buffer)
	}

	buffer, err := c.encodeValue(value, dataType)
	if err != nil {
		return fmt.Errorf("cannot encode value for %s: %w", address, err)
	}

	return c.writeArea(addr.Area, addr.Start, buffer)
}

// WriteDB writes a value to a Data Block
func (c *S7Client) WriteDB(dbNumber int, offset int, value interface{}, dataType string) error {
	buffer, err := c.encodeValue(value, dataType)
	if err != nil {
		return err
	}

	return c.client.AGWriteDB(dbNumber, offset, len(buffer), buffer)
}

// GetDataChangeChan returns the data change channel
func (c *S7Client) GetDataChangeChan() <-chan DataChangeEvent {
	return c.dataChangeCh
}

// IsConnected returns connection status
func (c *S7Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connected
}

// Helper functions

func (c *S7Client) hasValueChanged(key string, newValue interface{}) bool {
	c.mu.Lock()
	defer c.mu.Unlock()

	oldValue, exists := c.lastValues[key]
	if !exists || oldValue != newValue {
		c.lastValues[key] = newValue
		return true
	}
	return false
}

func (c *S7Client) getDataTypeSize(dataType string, length int) int {
	switch dataType {
	case "bool", "byte":
		return 1
	case "int16", "uint16":
		return 2
	case "int32", "uint32", "float32":
		return 4
	case "string":
		return length + 2 // S7 strings have 2 bytes header
	default:
		return 1
	}
}

func (c *S7Client) parseValue(buffer []byte, dataType string) (interface{}, error) {
	switch dataType {
	case "bool":
		return buffer[0] != 0, nil
	case "byte":
		return buffer[0], nil
	case "int16":
		// Manual parsing: big-endian int16
		if len(buffer) < 2 {
			return int16(0), fmt.Errorf("buffer too small for int16")
		}
		return int16(buffer[0])<<8 | int16(buffer[1]), nil
	case "int32":
		// Manual parsing: big-endian int32
		if len(buffer) < 4 {
			return int32(0), fmt.Errorf("buffer too small for int32")
		}
		return int32(buffer[0])<<24 | int32(buffer[1])<<16 | int32(buffer[2])<<8 | int32(buffer[3]), nil
	case "uint16":
		if len(buffer) < 2 {
			return uint16(0), fmt.Errorf("buffer too small for uint16")
		}
		return uint16(buffer[0])<<8 | uint16(buffer[1]), nil
	case "uint32":
		if len(buffer) < 4 {
			return uint32(0), fmt.Errorf("buffer too small for uint32")
		}
		return uint32(buffer[0])<<24 | uint32(buffer[1])<<16 | uint32(buffer[2])<<8 | uint32(buffer[3]), nil
	case "float32":
		// Manual parsing: big-endian float32
		if len(buffer) < 4 {
			return float32(0), fmt.Errorf("buffer too small for float32")
		}
		bits := uint32(buffer[0])<<24 | uint32(buffer[1])<<16 | uint32(buffer[2])<<8 | uint32(buffer[3])
		return math.Float32frombits(bits), nil
	case "string":
		// S7 strings have 2-byte header (max length, current length)
		if len(buffer) < 2 {
			return "", fmt.Errorf("buffer too small for string")
		}
		currentLength := int(buffer[1])
		if len(buffer) < currentLength+2 {
			return "", fmt.Errorf("buffer too small for string data")
		}
		return string(buffer[2 : 2+currentLength]), nil
	default:
		return nil, fmt.Errorf("unsupported data type: %s", dataType)
	}
}

// encodeValue serializes a value in S7 big-endian representation, matching
// parseValue.
func (c *S7Client) encodeValue(value interface{}, dataType string) ([]byte, error) {
	switch dataType {
	case "bool":
		boolVal, err := coerceBool(value)
		if err != nil {
			return nil, err
		}
		if boolVal {
			return []byte{1}, nil
		}
		return []byte{0}, nil

	case "byte":
		intVal, err := coerceInt64(value)
		if err != nil {
			return nil, err
		}
		return []byte{byte(intVal)}, nil

	case "int16", "uint16":
		intVal, err := coerceInt64(value)
		if err != nil {
			return nil, err
		}
		return []byte{byte(intVal >> 8), byte(intVal)}, nil

	case "int32", "uint32":
		intVal, err := coerceInt64(value)
		if err != nil {
			return nil, err
		}
		return []byte{byte(intVal >> 24), byte(intVal >> 16), byte(intVal >> 8), byte(intVal)}, nil

	case "float32":
		floatVal, err := coerceFloat64(value)
		if err != nil {
			return nil, err
		}
		bits := math.Float32bits(float32(floatVal))
		return []byte{byte(bits >> 24), byte(bits >> 16), byte(bits >> 8), byte(bits)}, nil

	default:
		return nil, fmt.Errorf("write not supported for data type: %s", dataType)
	}
}

// coerceBool accepts the value representations that arrive from Sparkplug
// commands (bool, numbers, strings).
func coerceBool(value interface{}) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		s := strings.TrimSpace(strings.ToLower(v))
		return s == "true" || s == "1", nil
	default:
		f, err := coerceFloat64(value)
		if err != nil {
			return false, fmt.Errorf("cannot convert %T to bool", value)
		}
		return f != 0, nil
	}
}

func coerceInt64(value interface{}) (int64, error) {
	switch v := value.(type) {
	case int:
		return int64(v), nil
	case int8:
		return int64(v), nil
	case int16:
		return int64(v), nil
	case int32:
		return int64(v), nil
	case int64:
		return v, nil
	case uint:
		return int64(v), nil
	case uint8:
		return int64(v), nil
	case uint16:
		return int64(v), nil
	case uint32:
		return int64(v), nil
	case uint64:
		return int64(v), nil
	case float32:
		return int64(v), nil
	case float64:
		return int64(v), nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	default:
		return 0, fmt.Errorf("cannot convert %T to integer", value)
	}
}

func coerceFloat64(value interface{}) (float64, error) {
	switch v := value.(type) {
	case float32:
		return float64(v), nil
	case float64:
		return v, nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(v), 64)
	default:
		intVal, err := coerceInt64(value)
		if err != nil {
			return 0, fmt.Errorf("cannot convert %T to float", value)
		}
		return float64(intVal), nil
	}
}
