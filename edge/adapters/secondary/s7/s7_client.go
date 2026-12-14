package s7

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robinson/gos7"
)

// areaDB marks a tag stored in a data block (the other areas are defined in
// s7_address.go).
const areaDB = 0x84

// plc is the subset of gos7.Client the driver uses; replaced in tests.
type plc interface {
	AGReadDB(dbNumber, start, size int, buffer []byte) error
	AGWriteDB(dbNumber, start, size int, buffer []byte) error
	AGReadMB(start, size int, buffer []byte) error
	AGWriteMB(start, size int, buffer []byte) error
	AGReadEB(start, size int, buffer []byte) error
	AGWriteEB(start, size int, buffer []byte) error
	AGReadAB(start, size int, buffer []byte) error
	AGWriteAB(start, size int, buffer []byte) error
}

// plcConn is an open PLC connection.
type plcConn interface {
	plc
	Close() error
}

// dialFunc opens a connection to a PLC; replaced in tests.
type dialFunc func(cfg S7PLC) (plcConn, error)

type gos7Conn struct {
	gos7.Client
	handler *gos7.TCPClientHandler
}

func (g *gos7Conn) Close() error { return g.handler.Close() }

func dialGos7(cfg S7PLC) (plcConn, error) {
	handler := gos7.NewTCPClientHandler(cfg.IP, cfg.Rack, cfg.Slot)
	handler.Timeout = 5 * time.Second
	handler.IdleTimeout = 30 * time.Second
	if err := handler.Connect(); err != nil {
		return nil, fmt.Errorf("failed to connect to PLC at %s (rack %d, slot %d): %w", cfg.IP, cfg.Rack, cfg.Slot, err)
	}
	return &gos7Conn{Client: gos7.NewClient(handler), handler: handler}, nil
}

// tag is a configured PLC variable, whatever its memory area.
type tag struct {
	Name        string
	DataType    string
	Area        int // areaDB, areaInputs, areaOutputs or areaMarkers
	DBNumber    int
	Start       int  // byte offset
	Bit         uint // bit number for bool tags when IsBit
	IsBit       bool
	Width       int // minimum width implied by the address
	Length      int // string capacity
	Writable    bool
	Address     string
	Description string
}

// S7Client reads and writes tags over one PLC connection. Requests are
// serialized: the gos7 transport is not safe for concurrent use.
type S7Client struct {
	mu  sync.Mutex
	plc plc
}

func newS7Client(p plc) *S7Client { return &S7Client{plc: p} }

// ReadTag reads and decodes a tag.
func (c *S7Client) ReadTag(t tag) (any, error) {
	buffer := make([]byte, readSize(t))
	c.mu.Lock()
	err := c.read(t.Area, t.DBNumber, t.Start, buffer)
	c.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if t.DataType == "bool" && t.IsBit {
		return buffer[0]&(1<<t.Bit) != 0, nil
	}
	return c.parseValue(buffer, t.DataType)
}

// WriteTag encodes and writes value to a tag. Bit writes are a
// read-modify-write of the containing byte, done under the client lock.
func (c *S7Client) WriteTag(t tag, value any) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	switch {
	case t.DataType == "bool" && t.IsBit:
		b, err := coerceBool(value)
		if err != nil {
			return fmt.Errorf("invalid value for %s: %w", t.Name, err)
		}
		buffer := make([]byte, 1)
		if err := c.read(t.Area, t.DBNumber, t.Start, buffer); err != nil {
			return fmt.Errorf("read-modify-write read failed for %s: %w", t.Name, err)
		}
		if b {
			buffer[0] |= 1 << t.Bit
		} else {
			buffer[0] &^= 1 << t.Bit
		}
		return c.write(t.Area, t.DBNumber, t.Start, buffer)
	case t.DataType == "string":
		buffer, err := encodeString(value, t.Length)
		if err != nil {
			return fmt.Errorf("invalid value for %s: %w", t.Name, err)
		}
		return c.write(t.Area, t.DBNumber, t.Start, buffer)
	default:
		buffer, err := c.encodeValue(value, t.DataType)
		if err != nil {
			return fmt.Errorf("invalid value for %s: %w", t.Name, err)
		}
		return c.write(t.Area, t.DBNumber, t.Start, buffer)
	}
}

func (c *S7Client) read(area, db, start int, buffer []byte) error {
	switch area {
	case areaDB:
		return c.plc.AGReadDB(db, start, len(buffer), buffer)
	case areaInputs:
		return c.plc.AGReadEB(start, len(buffer), buffer)
	case areaOutputs:
		return c.plc.AGReadAB(start, len(buffer), buffer)
	case areaMarkers:
		return c.plc.AGReadMB(start, len(buffer), buffer)
	default:
		return fmt.Errorf("unknown memory area 0x%x", area)
	}
}

func (c *S7Client) write(area, db, start int, buffer []byte) error {
	switch area {
	case areaDB:
		return c.plc.AGWriteDB(db, start, len(buffer), buffer)
	case areaInputs:
		return c.plc.AGWriteEB(start, len(buffer), buffer)
	case areaOutputs:
		return c.plc.AGWriteAB(start, len(buffer), buffer)
	case areaMarkers:
		return c.plc.AGWriteMB(start, len(buffer), buffer)
	default:
		return fmt.Errorf("unknown memory area 0x%x", area)
	}
}

// readSize is the number of bytes to read for a tag: enough for its data
// type, never less than the width implied by its address.
func readSize(t tag) int {
	size := dataTypeSize(t.DataType, t.Length)
	if size < t.Width {
		size = t.Width
	}
	return size
}

func dataTypeSize(dataType string, length int) int {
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

func (c *S7Client) parseValue(buffer []byte, dataType string) (any, error) {
	if len(buffer) < dataTypeSize(dataType, 0) {
		return nil, fmt.Errorf("buffer too small for %s", dataType)
	}
	switch dataType {
	case "bool":
		return buffer[0] != 0, nil
	case "byte":
		return buffer[0], nil
	case "int16":
		return int16(uint16(buffer[0])<<8 | uint16(buffer[1])), nil
	case "uint16":
		return uint16(buffer[0])<<8 | uint16(buffer[1]), nil
	case "int32":
		return int32(be32(buffer)), nil
	case "uint32":
		return be32(buffer), nil
	case "float32":
		return math.Float32frombits(be32(buffer)), nil
	case "string":
		// S7 strings have 2-byte header (max length, current length)
		currentLength := int(buffer[1])
		if len(buffer) < currentLength+2 {
			return "", fmt.Errorf("buffer too small for string data")
		}
		return string(buffer[2 : 2+currentLength]), nil
	default:
		return nil, fmt.Errorf("unsupported data type: %s", dataType)
	}
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// encodeValue serializes a scalar value in S7 big-endian representation,
// matching parseValue. Strings need their capacity: see encodeString.
func (c *S7Client) encodeValue(value any, dataType string) ([]byte, error) {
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
		if intVal < 0 || intVal > math.MaxUint8 {
			return nil, fmt.Errorf("value %d out of range for byte", intVal)
		}
		return []byte{byte(intVal)}, nil

	case "int16", "uint16":
		intVal, err := coerceInt64(value)
		if err != nil {
			return nil, err
		}
		if (dataType == "int16" && (intVal < math.MinInt16 || intVal > math.MaxInt16)) ||
			(dataType == "uint16" && (intVal < 0 || intVal > math.MaxUint16)) {
			return nil, fmt.Errorf("value %d out of range for %s", intVal, dataType)
		}
		return []byte{byte(intVal >> 8), byte(intVal)}, nil

	case "int32", "uint32":
		intVal, err := coerceInt64(value)
		if err != nil {
			return nil, err
		}
		if (dataType == "int32" && (intVal < math.MinInt32 || intVal > math.MaxInt32)) ||
			(dataType == "uint32" && (intVal < 0 || intVal > math.MaxUint32)) {
			return nil, fmt.Errorf("value %d out of range for %s", intVal, dataType)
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

// encodeString builds an S7 STRING (capacity, current length, characters).
func encodeString(value any, capacity int) ([]byte, error) {
	s, ok := value.(string)
	if !ok {
		s = fmt.Sprint(value)
	}
	if capacity <= 0 || capacity > 254 {
		return nil, fmt.Errorf("invalid string capacity %d", capacity)
	}
	if len(s) > capacity {
		return nil, fmt.Errorf("string of %d bytes exceeds capacity %d", len(s), capacity)
	}
	out := make([]byte, 2+len(s))
	out[0] = byte(capacity)
	out[1] = byte(len(s))
	copy(out[2:], s)
	return out, nil
}

// coerceBool accepts the value representations that arrive from Sparkplug
// commands (bool, numbers, strings).
func coerceBool(value any) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		s := strings.TrimSpace(strings.ToLower(v))
		switch s {
		case "true", "1", "on":
			return true, nil
		case "false", "0", "off", "":
			return false, nil
		}
		return false, fmt.Errorf("cannot convert %q to bool", v)
	default:
		f, err := coerceFloat64(value)
		if err != nil {
			return false, fmt.Errorf("cannot convert %T to bool", value)
		}
		return f != 0, nil
	}
}

func coerceInt64(value any) (int64, error) {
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
		if v > math.MaxInt64 {
			return 0, fmt.Errorf("value %d out of range", v)
		}
		return int64(v), nil
	case float32:
		return int64(v), nil
	case float64:
		return int64(v), nil
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case interface{ Int64() (int64, error) }: // json.Number
		return v.Int64()
	case string:
		return strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	default:
		return 0, fmt.Errorf("cannot convert %T to integer", value)
	}
}

func coerceFloat64(value any) (float64, error) {
	switch v := value.(type) {
	case float32:
		return float64(v), nil
	case float64:
		return v, nil
	case interface{ Float64() (float64, error) }: // json.Number
		return v.Float64()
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
