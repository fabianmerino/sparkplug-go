package dnp3

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"github.com/grid-x/serial"
)

// DNP3Client wraps DNP3 master functionality with connection management
// NOTE: This implementation handles TCP and Serial connections.
// Full DNP3 protocol implementation (frame building, CRC, parsing) would require
// a DNP3 library like github.com/automatak/dnp3 (C++ with Go bindings) or
// implementing the DNP3 protocol stack from scratch.
type DNP3Client struct {
	config      *DNP3Connection
	masterAddr  uint16
	outstations map[uint16]*OutstationState // address -> state
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.RWMutex
	isConnected bool
	timeout     time.Duration
	// Connection handles
	tcpConn    net.Conn     // TCP connection
	serialPort io.ReadWriteCloser // Serial port connection
}

// OutstationState tracks the state of an outstation
type OutstationState struct {
	Address     uint16
	LastSeen    time.Time
	IsOnline    bool
	SequenceNum uint8
}

// PointValue represents a DNP3 point value
type PointValue struct {
	Index     uint16
	Value     interface{}
	Quality   uint8
	Timestamp time.Time
}

// NewDNP3Client creates a new DNP3 master client
func NewDNP3Client(config *DNP3Connection, masterAddr uint16) *DNP3Client {
	ctx, cancel := context.WithCancel(context.Background())

	timeout := config.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}

	return &DNP3Client{
		config:      config,
		masterAddr:  masterAddr,
		outstations: make(map[uint16]*OutstationState),
		ctx:         ctx,
		cancel:      cancel,
		timeout:     timeout,
	}
}

// Connect establishes connection to DNP3 outstations
func (c *DNP3Client) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	log.Printf("DNP3Client: Connecting to %s (%s)", c.getConnectionString(), c.config.Type)

	var err error

	switch c.config.Type {
	case "tcp":
		// Open TCP socket connection
		c.tcpConn, err = net.DialTimeout("tcp", c.config.Address, c.timeout)
		if err != nil {
			return fmt.Errorf("failed to connect to TCP address %s: %w", c.config.Address, err)
		}
		log.Printf("DNP3Client: TCP connection established to %s", c.config.Address)

	case "serial":
		// Open serial port connection
		config := &serial.Config{
			Address:  c.config.SerialPort,
			BaudRate: c.config.BaudRate,
			DataBits: c.config.DataBits,
			StopBits: c.config.StopBits,
			Parity:   c.config.Parity,
			Timeout:  c.timeout,
		}

		c.serialPort, err = serial.Open(config)
		if err != nil {
			return fmt.Errorf("failed to open serial port %s: %w", c.config.SerialPort, err)
		}
		log.Printf("DNP3Client: Serial connection established on %s at %d baud", 
			c.config.SerialPort, c.config.BaudRate)

	default:
		return fmt.Errorf("unsupported connection type: %s", c.config.Type)
	}

	c.isConnected = true
	log.Printf("DNP3Client: Connected as master address %d", c.masterAddr)
	return nil
}

// Disconnect closes the DNP3 connection
func (c *DNP3Client) Disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.isConnected {
		return nil
	}

	// Close TCP connection if active
	if c.tcpConn != nil {
		if err := c.tcpConn.Close(); err != nil {
			log.Printf("DNP3Client: Error closing TCP connection: %v", err)
		}
		c.tcpConn = nil
	}

	// Close serial port if active
	if c.serialPort != nil {
		if err := c.serialPort.Close(); err != nil {
			log.Printf("DNP3Client: Error closing serial port: %v", err)
		}
		c.serialPort = nil
	}

	c.cancel()
	c.isConnected = false

	log.Printf("DNP3Client: Disconnected")
	return nil
}

// IsConnected returns the connection status
func (c *DNP3Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isConnected
}

// ReadBinaryInputs reads binary input points from an outstation
func (c *DNP3Client) ReadBinaryInputs(outstationAddr uint16, startIndex, count uint16) ([]PointValue, error) {
	if !c.isConnected {
		return nil, fmt.Errorf("not connected")
	}

	// TODO: Implement DNP3 read request
	// - Build DNP3 request frame (function code 1 - Read Binary Inputs)
	// - Send request with proper framing (start bytes, CRC, etc.)
	// - Parse response
	// - Extract point values and quality flags

	log.Printf("DNP3Client: Reading binary inputs from outstation %d, start=%d, count=%d",
		outstationAddr, startIndex, count)

	// Stub: return empty result
	return make([]PointValue, 0), nil
}

// ReadAnalogInputs reads analog input points from an outstation
func (c *DNP3Client) ReadAnalogInputs(outstationAddr uint16, startIndex, count uint16) ([]PointValue, error) {
	if !c.isConnected {
		return nil, fmt.Errorf("not connected")
	}

	// TODO: Implement DNP3 read request for analog inputs
	// Similar to ReadBinaryInputs but with analog object groups (30, 32)

	log.Printf("DNP3Client: Reading analog inputs from outstation %d, start=%d, count=%d",
		outstationAddr, startIndex, count)

	return make([]PointValue, 0), nil
}

// ReadCounters reads counter points from an outstation
func (c *DNP3Client) ReadCounters(outstationAddr uint16, startIndex, count uint16) ([]PointValue, error) {
	if !c.isConnected {
		return nil, fmt.Errorf("not connected")
	}

	// TODO: Implement DNP3 read request for counters
	// Counter object groups: 20, 21, 22, 23

	log.Printf("DNP3Client: Reading counters from outstation %d, start=%d, count=%d",
		outstationAddr, startIndex, count)

	return make([]PointValue, 0), nil
}

// WriteBinaryOutput writes a binary output (control) to an outstation
func (c *DNP3Client) WriteBinaryOutput(outstationAddr, index uint16, value bool) error {
	if !c.isConnected {
		return fmt.Errorf("not connected")
	}

	// TODO: Implement DNP3 control operation
	// - Use CROB (Control Relay Output Block) object group 12
	// - Support operate/select-before-operate patterns
	// - Handle response confirmation

	log.Printf("DNP3Client: Writing binary output to outstation %d, index=%d, value=%v",
		outstationAddr, index, value)

	return nil
}

// WriteAnalogOutput writes an analog output (setpoint) to an outstation
func (c *DNP3Client) WriteAnalogOutput(outstationAddr, index uint16, value float64) error {
	if !c.isConnected {
		return fmt.Errorf("not connected")
	}

	// TODO: Implement DNP3 analog output operation
	// Analog output object groups: 40, 41

	log.Printf("DNP3Client: Writing analog output to outstation %d, index=%d, value=%f",
		outstationAddr, index, value)

	return nil
}

// IntegrityPoll performs a Class 0 poll (full database scan) on an outstation
func (c *DNP3Client) IntegrityPoll(outstationAddr uint16) error {
	if !c.isConnected {
		return fmt.Errorf("not connected")
	}

	// TODO: Implement Class 0 (integrity) poll
	// Request all static data from the outstation

	log.Printf("DNP3Client: Performing integrity poll on outstation %d", outstationAddr)

	return nil
}

// EnableUnsolicited enables unsolicited responses from an outstation
func (c *DNP3Client) EnableUnsolicited(outstationAddr uint16) error {
	if !c.isConnected {
		return fmt.Errorf("not connected")
	}

	// TODO: Implement unsolicited enable
	// Function code 20 - Enable Unsolicited

	log.Printf("DNP3Client: Enabling unsolicited responses for outstation %d", outstationAddr)

	return nil
}

// getConnectionString returns a string representation of the connection
func (c *DNP3Client) getConnectionString() string {
	if c.config.Type == "tcp" {
		return c.config.Address
	}
	return fmt.Sprintf("%s @ %d baud", c.config.SerialPort, c.config.BaudRate)
}

// RegisterOutstation adds an outstation to track
func (c *DNP3Client) RegisterOutstation(addr uint16) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.outstations[addr] = &OutstationState{
		Address:  addr,
		LastSeen: time.Now(),
		IsOnline: false,
	}
}

// GetOutstationState returns the state of an outstation
func (c *DNP3Client) GetOutstationState(addr uint16) (*OutstationState, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	state, exists := c.outstations[addr]
	return state, exists
}
