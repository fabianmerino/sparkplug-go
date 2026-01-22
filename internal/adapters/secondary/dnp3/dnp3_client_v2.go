package dnp3

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"github.com/grid-x/serial"
	"github.com/nblair2/go-dnp3/dnp3"
)

// DNP3ClientV2 wraps DNP3 master functionality using the go-dnp3 library
// Handles TCP and Serial connections with real DNP3 protocol
type DNP3ClientV2 struct {
	config      *DNP3Connection
	masterAddr  uint16
	outstations map[uint16]*OutstationState
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.RWMutex
	isConnected bool
	timeout     time.Duration

	// Connection handles
	tcpConn    net.Conn
	serialPort io.ReadWriteCloser

	// Communication channels
	requestCh  chan *dnp3.Frame
	responseCh chan *dnp3.Frame
	errorCh    chan error

	// Sequence tracking per outstation
	sequences map[uint16]uint8 // outstation address -> sequence number
}

// NewDNP3ClientV2 creates a new DNP3 master client with real protocol support
func NewDNP3ClientV2(config *DNP3Connection, masterAddr uint16) *DNP3ClientV2 {
	ctx, cancel := context.WithCancel(context.Background())

	timeout := config.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}

	return &DNP3ClientV2{
		config:      config,
		masterAddr:  masterAddr,
		outstations: make(map[uint16]*OutstationState),
		ctx:         ctx,
		cancel:      cancel,
		timeout:     timeout,
		requestCh:   make(chan *dnp3.Frame, 10),
		responseCh:  make(chan *dnp3.Frame, 10),
		errorCh:     make(chan error, 10),
		sequences:   make(map[uint16]uint8),
	}
}

// Connect establishes connection to DNP3 outstations
func (c *DNP3ClientV2) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	log.Printf("DNP3Client: Connecting to %s (%s)", c.getConnectionString(), c.config.Type)

	var err error

	switch c.config.Type {
	case "tcp":
		c.tcpConn, err = net.DialTimeout("tcp", c.config.Address, c.timeout)
		if err != nil {
			return fmt.Errorf("failed to connect to TCP address %s: %w", c.config.Address, err)
		}
		log.Printf("DNP3Client: TCP connection established to %s", c.config.Address)

	case "serial":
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
		log.Printf("DNP3Client: Serial connection opened to %s", c.config.SerialPort)

	default:
		return fmt.Errorf("unsupported connection type: %s", c.config.Type)
	}

	c.isConnected = true

	// Start read/write goroutines
	go c.readLoop()
	go c.writeLoop()

	return nil
}

// readLoop continuously reads DNP3 frames from the connection
func (c *DNP3ClientV2) readLoop() {
	var reader io.Reader

	if c.config.Type == "tcp" {
		reader = c.tcpConn
	} else {
		reader = c.serialPort
	}

	br := bufio.NewReader(reader)

	for c.isConnected {
		// Read DNP3 frame
		frame := &dnp3.Frame{}

		// DNP3 frames start with 0x0564 (synchronization)
		data, err := c.readFrame(br)
		if err != nil {
			if c.isConnected {
				log.Printf("DNP3Client: Read error: %v", err)
				c.errorCh <- err
			}
			return
		}

		// Parse the DNP3 frame
		if err := frame.FromBytes(data); err != nil {
			log.Printf("DNP3Client: Failed to parse frame: %v", err)
			continue
		}

		// Extract points from the application layer
		if app, ok := frame.Application.(*dnp3.ApplicationResponse); ok {
			c.handleResponse(frame.DataLink.Source, app)
		}

		c.responseCh <- frame
	}
}

// readFrame reads a complete DNP3 frame from the connection
func (c *DNP3ClientV2) readFrame(r *bufio.Reader) ([]byte, error) {
	var frame []byte

	// Look for DNP3 synchronization bytes (0x0564)
	for {
		b1, err := r.ReadByte()
		if err != nil {
			return nil, err
		}

		if b1 == 0x05 {
			b2, err := r.ReadByte()
			if err != nil {
				return nil, err
			}

			if b2 == 0x64 {
				// Found sync - read length
				len1, err := r.ReadByte()
				if err != nil {
					return nil, err
				}

				// Reconstruct frame
				frame = []byte{b1, b2, len1}

				// Read remaining bytes based on length field
				// DNP3 frame structure: SYNC(2) + LEN(2) + CONTROL(1) + DST(2) + SRC(2) + CRC(2) + [payload] + CRC(2)
				frameLen := int(len1) + 10 // Approximate minimum

				remaining := make([]byte, frameLen)
				n, err := io.ReadAtLeast(r, remaining, frameLen-3)
				if err != nil && n == 0 {
					return nil, err
				}

				frame = append(frame, remaining[:n]...)
				return frame, nil
			}
		}
	}
}

// writeLoop handles sending DNP3 requests
func (c *DNP3ClientV2) writeLoop() {
	var writer io.Writer

	if c.config.Type == "tcp" {
		writer = c.tcpConn
	} else {
		writer = c.serialPort
	}

	for {
		select {
		case <-c.ctx.Done():
			return
		case frame := <-c.requestCh:
			data, err := frame.ToBytes()
			if err != nil {
				log.Printf("DNP3Client: Failed to serialize frame: %v", err)
				continue
			}

			_, err = writer.Write(data)
			if err != nil {
				log.Printf("DNP3Client: Failed to write to connection: %v", err)
				c.errorCh <- err
			}
		}
	}
}

// handleResponse processes responses from outstations
func (c *DNP3ClientV2) handleResponse(source uint16, resp *dnp3.ApplicationResponse) {
	// Extract points from response data
	for _, obj := range resp.GetData().Objects {
		log.Printf("DNP3Client: Object Group=%d Variation=%d", obj.Header.Group, obj.Header.Variation)

		for _, point := range obj.Points {
			log.Printf("DNP3Client: Point value=%v", point)
		}
	}
}

// IntegrityPoll sends an integrity poll request to an outstation
func (c *DNP3ClientV2) IntegrityPoll(outstationAddr uint16) error {
	c.mu.RLock()
	isConnected := c.isConnected
	c.mu.RUnlock()

	if !isConnected {
		return fmt.Errorf("not connected")
	}

	// Get sequence number for this outstation
	c.mu.Lock()
	seq := c.sequences[outstationAddr]
	c.sequences[outstationAddr] = (seq + 1) % 64
	c.mu.Unlock()

	// Build Integrity Poll request (Function Code 0 = Read)
	req := &dnp3.ApplicationRequest{}
	req.SetFunctionCode(byte(dnp3.Read))
	req.SetSequence(seq)

	// Set control fields
	ctrl := dnp3.ApplicationControl{
		First:       true,
		Final:       true,
		Confirm:     false,
		Unsolicited: false,
		Sequence:    seq,
	}
	req.SetControl(ctrl)

	// Build complete frame
	frame := &dnp3.Frame{
		DataLink: dnp3.DataLink{
			Synchronize: [2]byte{0x05, 0x64},
			Length:      0,
			Destination: outstationAddr,
			Source:      c.masterAddr,
		},
		Transport: dnp3.Transport{
			Final:    true,
			First:    true,
			Sequence: 0,
		},
		Application: req,
	}

	log.Printf("DNP3Client: Performing integrity poll on outstation %d", outstationAddr)
	c.requestCh <- frame
	return nil
}

// ReadBinaryInputs sends a read request for binary inputs
func (c *DNP3ClientV2) ReadBinaryInputs(outstationAddr uint16, start, count uint16) error {
	c.mu.RLock()
	isConnected := c.isConnected
	c.mu.RUnlock()

	if !isConnected {
		return fmt.Errorf("not connected")
	}

	log.Printf("DNP3Client: Reading binary inputs from outstation %d, start=%d, count=%d",
		outstationAddr, start, count)

	return c.sendReadRequest(outstationAddr, 1, 2, start, count) // Group 1, Variation 2
}

// ReadAnalogInputs sends a read request for analog inputs
func (c *DNP3ClientV2) ReadAnalogInputs(outstationAddr uint16, start, count uint16) error {
	c.mu.RLock()
	isConnected := c.isConnected
	c.mu.RUnlock()

	if !isConnected {
		return fmt.Errorf("not connected")
	}

	log.Printf("DNP3Client: Reading analog inputs from outstation %d, start=%d, count=%d",
		outstationAddr, start, count)

	return c.sendReadRequest(outstationAddr, 30, 4, start, count) // Group 30, Variation 4 (32-bit float)
}

// ReadCounters sends a read request for counters
func (c *DNP3ClientV2) ReadCounters(outstationAddr uint16, start, count uint16) error {
	c.mu.RLock()
	isConnected := c.isConnected
	c.mu.RUnlock()

	if !isConnected {
		return fmt.Errorf("not connected")
	}

	log.Printf("DNP3Client: Reading counters from outstation %d, start=%d, count=%d",
		outstationAddr, start, count)

	return c.sendReadRequest(outstationAddr, 20, 1, start, count) // Group 20, Variation 1 (32-bit)
}

// sendReadRequest sends a read request for a specific object type and range
func (c *DNP3ClientV2) sendReadRequest(outstationAddr uint16, group, variation uint8, start, count uint16) error {
	// Get sequence number
	c.mu.Lock()
	seq := c.sequences[outstationAddr]
	c.sequences[outstationAddr] = (seq + 1) % 64
	c.mu.Unlock()

	// Build request with object header and range field
	req := &dnp3.ApplicationRequest{}
	req.SetFunctionCode(byte(dnp3.Read))
	req.SetSequence(seq)

	// Set control fields
	ctrl := dnp3.ApplicationControl{
		First:       true,
		Final:       true,
		Confirm:     false,
		Unsolicited: false,
		Sequence:    seq,
	}
	req.SetControl(ctrl)

	// Create data payload with object header and range
	appData := &dnp3.ApplicationData{}

	// Build object header
	header := &dnp3.ObjectHeader{
		Group:           group,
		Variation:       variation,
		PointPrefixCode: dnp3.OctetIndex2, // 2-byte indices
		RangeSpecCode:   dnp3.StartStop2,  // 2-byte start/stop
		RangeField: &dnp3.RangeField1{
			Start: start,
			Stop:  start + count - 1,
		},
	}

	// Create data object
	dataObj := &dnp3.DataObject{
		Header: *header,
		Points: []dnp3.Point{}, // For reads, points can be empty
	}

	appData.Objects = append(appData.Objects, *dataObj)
	req.SetData(*appData)

	// Build complete frame
	frame := &dnp3.Frame{
		DataLink: dnp3.DataLink{
			Synchronize: [2]byte{0x05, 0x64},
			Length:      0,
			Destination: outstationAddr,
			Source:      c.masterAddr,
		},
		Transport: dnp3.Transport{
			Final:    true,
			First:    true,
			Sequence: 0,
		},
		Application: req,
	}

	c.requestCh <- frame
	return nil
}

// Disconnect closes the connection
func (c *DNP3ClientV2) Disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.isConnected {
		return nil
	}

	c.isConnected = false
	c.cancel()

	if c.tcpConn != nil {
		c.tcpConn.Close()
		c.tcpConn = nil
	}

	if c.serialPort != nil {
		c.serialPort.Close()
		c.serialPort = nil
	}

	log.Printf("DNP3Client: Disconnected")
	return nil
}

// IsConnected returns the connection status
func (c *DNP3ClientV2) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isConnected
}

// getConnectionString returns a formatted connection string
func (c *DNP3ClientV2) getConnectionString() string {
	if c.config.Type == "tcp" {
		return c.config.Address
	}
	return c.config.SerialPort
}
