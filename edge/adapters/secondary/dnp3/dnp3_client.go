package dnp3

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"sync"
	"time"

	"github.com/grid-x/serial"
	godnp3 "github.com/nblair2/go-dnp3/dnp3"
)

// Point categories, derived from DNP3 object groups.
const (
	GroupBinaryInput        uint8 = 1
	GroupBinaryInputEvent   uint8 = 2
	GroupDoubleBinaryInput  uint8 = 3
	GroupBinaryOutput       uint8 = 10
	GroupCROB               uint8 = 12
	GroupCounter            uint8 = 20
	GroupFrozenCounter      uint8 = 21
	GroupCounterEvent       uint8 = 22
	GroupAnalogInput        uint8 = 30
	GroupFrozenAnalogInput  uint8 = 31
	GroupAnalogInputEvent   uint8 = 32
	GroupAnalogOutputStatus uint8 = 40
	GroupAnalogOutput       uint8 = 41
)

// CROB control codes (IEEE-1815 Table 11-8)
const (
	crobLatchOn  byte = 0x03
	crobLatchOff byte = 0x04
)

// DNP3Client is a DNP3 master implementing synchronous request/response
// transactions over TCP or serial using the go-dnp3 frame codec.
type DNP3Client struct {
	config          *DNP3Connection
	masterAddr      uint16
	outstations     map[uint16]*OutstationState
	ctx             context.Context
	cancel          context.CancelFunc
	mu              sync.RWMutex // protects connection state
	txMu            sync.Mutex   // serializes transactions on the channel
	isConnected     bool
	timeout         time.Duration // connect timeout
	responseTimeout time.Duration

	// Connection handles
	tcpConn    net.Conn
	serialPort io.ReadWriteCloser
	reader     *bufio.Reader

	transportSeq uint8
	appSeqs      map[uint16]uint8 // outstation address -> application sequence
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
	Group     uint8
	Value     interface{}
	Quality   uint8 // raw DNP3 flags byte; bit 0 = online
	Timestamp time.Time
}

// Online reports whether the point's quality flags mark it online.
// Points from variations without flags are assumed online.
func (p PointValue) Online() bool {
	return p.Quality&0x01 != 0
}

// NewDNP3Client creates a new DNP3 master client
func NewDNP3Client(config *DNP3Connection, masterAddr uint16) *DNP3Client {
	ctx, cancel := context.WithCancel(context.Background())

	timeout := config.Timeout
	if timeout == 0 {
		timeout = 10 * time.Second
	}

	return &DNP3Client{
		config:          config,
		masterAddr:      masterAddr,
		outstations:     make(map[uint16]*OutstationState),
		ctx:             ctx,
		cancel:          cancel,
		timeout:         timeout,
		responseTimeout: 5 * time.Second,
		appSeqs:         make(map[uint16]uint8),
	}
}

// SetResponseTimeout overrides the default per-request response timeout.
func (c *DNP3Client) SetResponseTimeout(d time.Duration) {
	if d > 0 {
		c.responseTimeout = d
	}
}

// Connect establishes the channel to the DNP3 outstations
func (c *DNP3Client) Connect() error {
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
		c.reader = bufio.NewReader(c.tcpConn)
		log.Printf("DNP3Client: TCP connection established to %s", c.config.Address)

	case "serial":
		config := &serial.Config{
			Address:  c.config.SerialPort,
			BaudRate: c.config.BaudRate,
			DataBits: c.config.DataBits,
			StopBits: c.config.StopBits,
			Parity:   c.config.Parity,
			Timeout:  c.responseTimeout,
		}

		c.serialPort, err = serial.Open(config)
		if err != nil {
			return fmt.Errorf("failed to open serial port %s: %w", c.config.SerialPort, err)
		}
		c.reader = bufio.NewReader(c.serialPort)
		log.Printf("DNP3Client: Serial connection established on %s at %d baud",
			c.config.SerialPort, c.config.BaudRate)

	default:
		return fmt.Errorf("unsupported connection type: %s", c.config.Type)
	}

	c.isConnected = true
	log.Printf("DNP3Client: Connected as master address %d", c.masterAddr)
	return nil
}

// Disconnect closes the DNP3 channel
func (c *DNP3Client) Disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closeLocked()
}

func (c *DNP3Client) closeLocked() error {
	if !c.isConnected && c.tcpConn == nil && c.serialPort == nil {
		return nil
	}

	if c.tcpConn != nil {
		if err := c.tcpConn.Close(); err != nil {
			log.Printf("DNP3Client: Error closing TCP connection: %v", err)
		}
		c.tcpConn = nil
	}

	if c.serialPort != nil {
		if err := c.serialPort.Close(); err != nil {
			log.Printf("DNP3Client: Error closing serial port: %v", err)
		}
		c.serialPort = nil
	}

	c.reader = nil
	c.isConnected = false

	log.Printf("DNP3Client: Disconnected")
	return nil
}

// Reconnect tears down and re-establishes the channel.
func (c *DNP3Client) Reconnect() error {
	c.mu.Lock()
	_ = c.closeLocked()
	c.mu.Unlock()
	return c.Connect()
}

// IsConnected returns the connection status
func (c *DNP3Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isConnected
}

func (c *DNP3Client) markDisconnected() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.isConnected = false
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

func (c *DNP3Client) markOutstationOnline(addr uint16, online bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	state, exists := c.outstations[addr]
	if !exists {
		state = &OutstationState{Address: addr}
		c.outstations[addr] = state
	}
	state.IsOnline = online
	if online {
		state.LastSeen = time.Now()
	}
}

// IntegrityPoll performs a Class 1/2/3/0 poll returning every static point
// (and any buffered events) the outstation reports.
func (c *DNP3Client) IntegrityPoll(outstationAddr uint16) ([]PointValue, error) {
	req := newReadRequest()
	for _, variation := range []uint8{2, 3, 4, 1} { // class 1, 2, 3, then 0
		req.Data.Objects = append(req.Data.Objects, godnp3.DataObject{
			Header: godnp3.ObjectHeader{
				Group:           60,
				Variation:       variation,
				PointPrefixCode: godnp3.NoPrefix,
				RangeSpecCode:   godnp3.NoRangeField,
				RangeField:      &godnp3.RangeField6{},
			},
		})
	}

	resp, err := c.transact(outstationAddr, req)
	if err != nil {
		return nil, fmt.Errorf("integrity poll of outstation %d failed: %w", outstationAddr, err)
	}

	return decodeResponsePoints(resp), nil
}

// ReadBinaryInputs reads binary input points from an outstation
func (c *DNP3Client) ReadBinaryInputs(outstationAddr uint16, startIndex, count uint16) ([]PointValue, error) {
	return c.readRange(outstationAddr, GroupBinaryInput, startIndex, count)
}

// ReadAnalogInputs reads analog input points from an outstation
func (c *DNP3Client) ReadAnalogInputs(outstationAddr uint16, startIndex, count uint16) ([]PointValue, error) {
	return c.readRange(outstationAddr, GroupAnalogInput, startIndex, count)
}

// ReadCounters reads counter points from an outstation
func (c *DNP3Client) ReadCounters(outstationAddr uint16, startIndex, count uint16) ([]PointValue, error) {
	return c.readRange(outstationAddr, GroupCounter, startIndex, count)
}

// readRange issues a Read of group/variation-0 (any variation) for a
// start/stop index range and decodes the returned points.
func (c *DNP3Client) readRange(outstationAddr uint16, group uint8, startIndex, count uint16) ([]PointValue, error) {
	if count == 0 {
		return nil, errors.New("count must be at least 1")
	}

	req := newReadRequest()
	req.Data.Objects = append(req.Data.Objects, godnp3.DataObject{
		Header: godnp3.ObjectHeader{
			Group:           group,
			Variation:       0, // any variation: outstation picks its default
			PointPrefixCode: godnp3.NoPrefix,
			RangeSpecCode:   godnp3.StartStop2,
			RangeField: &godnp3.RangeField1{
				Start: startIndex,
				Stop:  startIndex + count - 1,
			},
		},
	})

	resp, err := c.transact(outstationAddr, req)
	if err != nil {
		return nil, fmt.Errorf("read of group %d from outstation %d failed: %w",
			group, outstationAddr, err)
	}

	return decodeResponsePoints(resp), nil
}

// WriteBinaryOutput operates a binary output via CROB (group 12 var 1)
// using Direct Operate.
func (c *DNP3Client) WriteBinaryOutput(outstationAddr, index uint16, value bool) error {
	controlCode := crobLatchOff
	if value {
		controlCode = crobLatchOn
	}

	// CROB: control(1) count(1) on-time(4 LE) off-time(4 LE) status(1)
	crob := make([]byte, 11)
	crob[0] = controlCode
	crob[1] = 1 // operate once

	return c.directOperate(outstationAddr, godnp3.DataObject{
		Header: crobHeader(GroupCROB, 1),
		Points: []godnp3.Point{&godnp3.PointNBytes{
			Prefix: le16(index),
			Value:  crob,
		}},
	})
}

// WriteAnalogOutput writes an analog output setpoint (group 41 var 3,
// single-precision float) using Direct Operate.
func (c *DNP3Client) WriteAnalogOutput(outstationAddr, index uint16, value float64) error {
	// value(4 LE float32) + status(1)
	payload := make([]byte, 5)
	binary.LittleEndian.PutUint32(payload, math.Float32bits(float32(value)))

	return c.directOperate(outstationAddr, godnp3.DataObject{
		Header: crobHeader(GroupAnalogOutput, 3),
		Points: []godnp3.Point{&godnp3.PointNBytes{
			Prefix: le16(index),
			Value:  payload,
		}},
	})
}

// crobHeader builds the object header used for control operations:
// 2-octet index prefix with a 1-octet count.
func crobHeader(group, variation uint8) godnp3.ObjectHeader {
	return godnp3.ObjectHeader{
		Group:           group,
		Variation:       variation,
		PointPrefixCode: godnp3.OctetIndex2,
		RangeSpecCode:   godnp3.Count1,
		RangeField:      &godnp3.RangeField7{Count: 1},
	}
}

// directOperate sends a Direct Operate request and validates the echoed
// command status byte.
func (c *DNP3Client) directOperate(outstationAddr uint16, object godnp3.DataObject) error {
	req := &godnp3.ApplicationRequest{}
	req.SetFunctionCode(byte(godnp3.DirOperate))
	req.Data.Objects = append(req.Data.Objects, object)

	resp, err := c.transact(outstationAddr, req)
	if err != nil {
		return fmt.Errorf("direct operate on outstation %d failed: %w", outstationAddr, err)
	}

	if resp.InternalIndications.BadFunction || resp.InternalIndications.ObjectUnknown ||
		resp.InternalIndications.ParameterError {
		return fmt.Errorf("outstation %d rejected control: IIN %v",
			outstationAddr, resp.InternalIndications)
	}

	// The outstation echoes the control object; the last byte is the status
	// code (0 = success).
	for _, obj := range resp.GetData().Objects {
		if obj.Header.Group != object.Header.Group {
			continue
		}
		for _, point := range obj.Points {
			if p, ok := point.(*godnp3.PointNBytes); ok && len(p.Value) > 0 {
				if status := p.Value[len(p.Value)-1]; status != 0 {
					return fmt.Errorf("outstation %d control failed with status %d",
						outstationAddr, status)
				}
			}
		}
	}

	return nil
}

// EnableUnsolicited enables unsolicited responses for classes 1-3.
// Note: this master polls synchronously and does not listen for unsolicited
// data between polls; most deployments should leave this disabled.
func (c *DNP3Client) EnableUnsolicited(outstationAddr uint16) error {
	req := &godnp3.ApplicationRequest{}
	req.SetFunctionCode(byte(godnp3.EnableUnsolicited))
	for _, variation := range []uint8{2, 3, 4} {
		req.Data.Objects = append(req.Data.Objects, godnp3.DataObject{
			Header: godnp3.ObjectHeader{
				Group:           60,
				Variation:       variation,
				PointPrefixCode: godnp3.NoPrefix,
				RangeSpecCode:   godnp3.NoRangeField,
				RangeField:      &godnp3.RangeField6{},
			},
		})
	}

	resp, err := c.transact(outstationAddr, req)
	if err != nil {
		return fmt.Errorf("enable unsolicited on outstation %d failed: %w", outstationAddr, err)
	}
	if resp.InternalIndications.BadFunction {
		return fmt.Errorf("outstation %d does not support unsolicited responses", outstationAddr)
	}
	return nil
}

// --- transaction engine ---

func newReadRequest() *godnp3.ApplicationRequest {
	req := &godnp3.ApplicationRequest{}
	req.SetFunctionCode(byte(godnp3.Read))
	return req
}

// transact sends one application request and waits for the complete
// (possibly multi-fragment) response from the addressed outstation.
func (c *DNP3Client) transact(outstationAddr uint16, req *godnp3.ApplicationRequest) (*godnp3.ApplicationResponse, error) {
	if !c.IsConnected() {
		return nil, errors.New("not connected")
	}

	c.txMu.Lock()
	defer c.txMu.Unlock()

	seq := c.nextAppSeq(outstationAddr)
	req.SetControl(godnp3.ApplicationControl{
		First:    true,
		Final:    true,
		Sequence: seq,
	})

	if err := c.sendFrame(outstationAddr, req); err != nil {
		c.markDisconnected()
		return nil, err
	}

	resp, err := c.awaitResponse(outstationAddr)
	if err != nil {
		if isChannelError(err) {
			c.markDisconnected()
		}
		c.markOutstationOnline(outstationAddr, false)
		return nil, err
	}

	c.markOutstationOnline(outstationAddr, true)

	// Honor application-layer confirmation requests (e.g. responses
	// containing events).
	if resp.Control.Confirm {
		confirm := &godnp3.ApplicationRequest{}
		confirm.SetFunctionCode(byte(godnp3.Confirm))
		confirm.SetControl(godnp3.ApplicationControl{
			First:    true,
			Final:    true,
			Sequence: resp.Control.Sequence,
		})
		if err := c.sendFrame(outstationAddr, confirm); err != nil {
			log.Printf("DNP3Client: failed to send confirm to outstation %d: %v", outstationAddr, err)
		}
	}

	return resp, nil
}

// sendFrame wraps an application request in transport + data link layers and
// writes it to the channel.
func (c *DNP3Client) sendFrame(outstationAddr uint16, app *godnp3.ApplicationRequest) error {
	frame := &godnp3.Frame{
		DataLink: godnp3.DataLink{
			Control: godnp3.DataLinkControl{
				Direction:    true, // master -> outstation
				Primary:      true,
				FunctionCode: godnp3.UnconfirmedUserData,
			},
			Destination: outstationAddr,
			Source:      c.masterAddr,
		},
		Transport: godnp3.Transport{
			First:    true,
			Final:    true,
			Sequence: c.nextTransportSeq(),
		},
		Application: app,
	}

	data, err := frame.ToBytes()
	if err != nil {
		return fmt.Errorf("failed to encode DNP3 frame: %w", err)
	}

	writer := c.currentWriter()
	if writer == nil {
		return errors.New("not connected")
	}

	if _, err := writer.Write(data); err != nil {
		return fmt.Errorf("failed to write DNP3 frame: %w", err)
	}
	return nil
}

// awaitResponse reads link frames until the full application response from
// the addressed outstation has been reassembled.
func (c *DNP3Client) awaitResponse(outstationAddr uint16) (*godnp3.ApplicationResponse, error) {
	deadline := time.Now().Add(c.responseTimeout)

	var assembled []byte

	for {
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timeout waiting for response from outstation %d", outstationAddr)
		}

		raw, err := c.readLinkFrame(deadline)
		if err != nil {
			return nil, err
		}

		var dataLink godnp3.DataLink
		if err := dataLink.FromBytes(raw[:10]); err != nil {
			// Bad header CRC or spurious sync match: keep scanning.
			log.Printf("DNP3Client: discarding invalid frame: %v", err)
			continue
		}

		if dataLink.Source != outstationAddr || dataLink.Destination != c.masterAddr {
			log.Printf("DNP3Client: ignoring frame from %d to %d", dataLink.Source, dataLink.Destination)
			continue
		}

		if len(raw) == 10 {
			continue // link-layer only frame (ACK, link status)
		}

		var transport godnp3.Transport
		payload, err := transport.FromBytes(raw[10:])
		if err != nil {
			log.Printf("DNP3Client: discarding frame with bad body CRC: %v", err)
			continue
		}

		if transport.First {
			assembled = assembled[:0]
		}
		assembled = append(assembled, payload...)

		if !transport.Final {
			continue
		}

		resp := &godnp3.ApplicationResponse{}
		if err := resp.FromBytes(assembled); err != nil {
			return nil, fmt.Errorf("failed to parse application response: %w", err)
		}
		return resp, nil
	}
}

// readLinkFrame scans for the 0x0564 sync bytes and reads exactly one link
// frame (header + body with per-block CRCs).
func (c *DNP3Client) readLinkFrame(deadline time.Time) ([]byte, error) {
	reader := c.currentReader()
	if reader == nil {
		return nil, errors.New("not connected")
	}

	c.applyReadDeadline(deadline)

	// Scan for sync bytes
	for {
		if time.Now().After(deadline) {
			return nil, errors.New("timeout scanning for frame sync")
		}

		b1, err := reader.ReadByte()
		if err != nil {
			return nil, fmt.Errorf("read error: %w", err)
		}
		if b1 != 0x05 {
			continue
		}

		b2, err := reader.ReadByte()
		if err != nil {
			return nil, fmt.Errorf("read error: %w", err)
		}
		if b2 != 0x64 {
			continue
		}
		break
	}

	// Remaining header: LEN(1) CTRL(1) DST(2) SRC(2) CRC(2)
	header := make([]byte, 10)
	header[0], header[1] = 0x05, 0x64
	if _, err := io.ReadFull(reader, header[2:]); err != nil {
		return nil, fmt.Errorf("read error on frame header: %w", err)
	}

	// LEN counts CTRL+DST+SRC (5) plus user data, excluding all CRCs.
	length := int(header[2])
	if length < 5 {
		return nil, fmt.Errorf("invalid frame length %d", length)
	}

	userLen := length - 5
	if userLen == 0 {
		return header, nil
	}

	// Body carries a 2-byte CRC after every 16-byte block.
	blocks := (userLen + 15) / 16
	body := make([]byte, userLen+2*blocks)
	if _, err := io.ReadFull(reader, body); err != nil {
		return nil, fmt.Errorf("read error on frame body: %w", err)
	}

	return append(header, body...), nil
}

func (c *DNP3Client) currentReader() *bufio.Reader {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.reader
}

func (c *DNP3Client) currentWriter() io.Writer {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.tcpConn != nil {
		return c.tcpConn
	}
	if c.serialPort != nil {
		return c.serialPort
	}
	return nil
}

func (c *DNP3Client) applyReadDeadline(deadline time.Time) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.tcpConn != nil {
		_ = c.tcpConn.SetReadDeadline(deadline)
	}
	// Serial reads are bounded by the port's configured timeout.
}

func (c *DNP3Client) nextTransportSeq() uint8 {
	c.mu.Lock()
	defer c.mu.Unlock()
	seq := c.transportSeq
	c.transportSeq = (c.transportSeq + 1) % 64
	return seq
}

func (c *DNP3Client) nextAppSeq(outstationAddr uint16) uint8 {
	c.mu.Lock()
	defer c.mu.Unlock()
	seq := c.appSeqs[outstationAddr]
	c.appSeqs[outstationAddr] = (seq + 1) % 15 // library limits sequence to 0-14
	return seq
}

// isChannelError reports whether an error means the channel itself is dead
// (as opposed to an unresponsive outstation).
func isChannelError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return !netErr.Timeout()
	}
	return false
}

func le16(v uint16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, v)
	return b
}

// --- response decoding ---

// decodeResponsePoints extracts typed point values from every object in an
// application response.
func decodeResponsePoints(resp *godnp3.ApplicationResponse) []PointValue {
	var points []PointValue

	now := time.Now()
	data := resp.GetData()

	for _, obj := range data.Objects {
		group := obj.Header.Group
		variation := obj.Header.Variation

		startIndex, sequential := rangeStart(obj.Header.RangeField)

		for i, point := range obj.Points {
			index, ok := pointIndex(point, startIndex, i, sequential,
				obj.Header.PointPrefixCode.GetPointPrefixSize())
			if !ok {
				continue
			}

			value, quality, timestamp, ok := decodePoint(group, variation, point)
			if !ok {
				continue
			}
			if timestamp.IsZero() {
				timestamp = now
			}

			points = append(points, PointValue{
				Index:     index,
				Group:     group,
				Value:     value,
				Quality:   quality,
				Timestamp: timestamp,
			})
		}
	}

	return points
}

// rangeStart returns the first point index for start/stop ranges. For
// count-based ranges the index must come from each point's prefix.
func rangeStart(rf godnp3.RangeField) (uint16, bool) {
	switch r := rf.(type) {
	case *godnp3.RangeField0:
		return uint16(r.Start), true
	case *godnp3.RangeField1:
		return r.Start, true
	case *godnp3.RangeField2:
		return uint16(r.Start), true
	default:
		return 0, false
	}
}

// pointIndex resolves a point's index either from its prefix bytes or from
// its position in a sequential range.
func pointIndex(point godnp3.Point, start uint16, position int, sequential bool, prefixSize int) (uint16, bool) {
	if prefixSize > 0 {
		prefix := extractPrefix(point)
		switch len(prefix) {
		case 1:
			return uint16(prefix[0]), true
		case 2:
			return binary.LittleEndian.Uint16(prefix), true
		case 4:
			return uint16(binary.LittleEndian.Uint32(prefix)), true
		}
		return 0, false
	}

	if sequential {
		return start + uint16(position), true
	}

	return 0, false
}

func extractPrefix(point godnp3.Point) []byte {
	switch p := point.(type) {
	case *godnp3.Point1BitFlags:
		return p.Prefix
	case *godnp3.PointNBytes:
		return p.Prefix
	case *godnp3.PointNBytesFlags:
		return p.Prefix
	case *godnp3.PointNBytesFlagsAbsTime:
		return p.Prefix
	case *godnp3.PointNBytesAbsTime:
		return p.Prefix
	case *godnp3.PointNBytesRelTime:
		return p.Prefix
	default:
		return nil
	}
}

// decodePoint converts a raw library point into a typed value plus quality
// flags. Returns ok=false for groups that carry no process data (time
// objects, IIN, command echoes).
func decodePoint(group, variation uint8, point godnp3.Point) (interface{}, uint8, time.Time, bool) {
	// Only decode process-data groups.
	switch group {
	case GroupBinaryInput, GroupBinaryInputEvent, GroupDoubleBinaryInput, GroupBinaryOutput,
		GroupCounter, GroupFrozenCounter, GroupCounterEvent,
		GroupAnalogInput, GroupFrozenAnalogInput, GroupAnalogInputEvent, GroupAnalogOutputStatus:
	default:
		return nil, 0, time.Time{}, false
	}

	const onlineFlag uint8 = 0x01

	switch p := point.(type) {
	case *godnp3.Point1Bit:
		return p.Value, onlineFlag, time.Time{}, true

	case *godnp3.Point1BitFlags:
		return p.Value, p.Flags.ToByte(), time.Time{}, true

	case *godnp3.Point2Bits:
		// Double-bit binary: bit pair 10 = determined ON
		return p.Value[1], onlineFlag, time.Time{}, true

	case *godnp3.PointNBytesFlags:
		value, ok := decodeNumericBytes(group, variation, p.Value)
		return value, p.Flags.ToByte(), time.Time{}, ok

	case *godnp3.PointNBytesFlagsAbsTime:
		value, ok := decodeNumericBytes(group, variation, p.Value)
		return value, p.Flags.ToByte(), p.AbsoluteTime, ok

	case *godnp3.PointNBytesAbsTime:
		value, flags, ok := decodeFlagPrefixedBytes(group, variation, p.Value)
		return value, flags, p.AbsoluteTime, ok

	case *godnp3.PointNBytesRelTime:
		value, flags, ok := decodeFlagPrefixedBytes(group, variation, p.Value)
		return value, flags, time.Time{}, ok

	case *godnp3.PointNBytes:
		// Static no-flag variations (e.g. 30v3/30v4, 20v5/20v6) carry the
		// bare value; event variations built as PointNBytes (group 2, 32, 22)
		// lead with a flags byte.
		if isEventGroup(group) || isBinaryEventVariation(group, variation) {
			value, flags, ok := decodeFlagPrefixedBytes(group, variation, p.Value)
			return value, flags, time.Time{}, ok
		}
		value, ok := decodeNumericBytes(group, variation, p.Value)
		return value, onlineFlag, time.Time{}, ok

	default:
		return nil, 0, time.Time{}, false
	}
}

func isEventGroup(group uint8) bool {
	return group == GroupBinaryInputEvent || group == GroupCounterEvent || group == GroupAnalogInputEvent
}

func isBinaryEventVariation(group, variation uint8) bool {
	return group == GroupBinaryInputEvent && variation >= 1
}

// decodeFlagPrefixedBytes decodes event payloads where the first byte holds
// the DNP3 quality flags and the remainder holds the value.
func decodeFlagPrefixedBytes(group, variation uint8, data []byte) (interface{}, uint8, bool) {
	if len(data) == 0 {
		return nil, 0, false
	}

	flags := data[0]

	if group == GroupBinaryInputEvent {
		// Binary events pack state in bit 7 of the flags byte.
		return flags&0x80 != 0, flags & 0x7F, true
	}

	value, ok := decodeNumericBytes(group, variation, data[1:])
	return value, flags, ok
}

// decodeNumericBytes decodes a little-endian numeric value based on the
// point category and payload width.
func decodeNumericBytes(group, variation uint8, data []byte) (interface{}, bool) {
	isCounter := group == GroupCounter || group == GroupFrozenCounter || group == GroupCounterEvent
	isFloat := isFloatVariation(group, variation)

	switch len(data) {
	case 1:
		return data[0] != 0, true
	case 2:
		if isCounter {
			return binary.LittleEndian.Uint16(data), true
		}
		return int16(binary.LittleEndian.Uint16(data)), true
	case 4:
		if isCounter {
			return binary.LittleEndian.Uint32(data), true
		}
		if isFloat {
			return math.Float32frombits(binary.LittleEndian.Uint32(data)), true
		}
		return int32(binary.LittleEndian.Uint32(data)), true
	case 8:
		return math.Float64frombits(binary.LittleEndian.Uint64(data)), true
	default:
		return nil, false
	}
}

// isFloatVariation reports whether the group/variation pair carries an IEEE
// floating point value.
func isFloatVariation(group, variation uint8) bool {
	switch group {
	case GroupAnalogInput: // 30
		return variation == 5 || variation == 6
	case GroupFrozenAnalogInput: // 31
		return variation == 7 || variation == 8
	case GroupAnalogInputEvent: // 32
		return variation >= 5 && variation <= 8
	case GroupAnalogOutputStatus: // 40
		return variation == 3 || variation == 4
	}
	return false
}

// getConnectionString returns a string representation of the connection
func (c *DNP3Client) getConnectionString() string {
	if c.config.Type == "tcp" {
		return c.config.Address
	}
	return fmt.Sprintf("%s @ %d baud", c.config.SerialPort, c.config.BaudRate)
}
