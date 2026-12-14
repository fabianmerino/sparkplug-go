package modbus

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"github.com/fabianmerino/sparkplug-go/core/domain"
)

// registerWidth returns how many 16-bit registers a value of dataType uses.
func registerWidth(reg ModbusRegister) uint16 {
	switch strings.ToUpper(reg.DataType) {
	case "INT32", "UINT32", "FLOAT32", "FLOAT32-IEEE":
		return 2
	case "STRING":
		if n := len(reg.Address); n > 0 {
			return uint16(n)
		}
		return 1
	default:
		return 1
	}
}

// isScaled reports whether the raw value is converted with a scale factor
// (or is a fixed-point type), in which case it is published as Double.
func isScaled(reg ModbusRegister) bool {
	dt := strings.ToUpper(reg.DataType)
	return dt == "FIXED" || dt == "UFIXED" || (reg.Scale != 0 && reg.Scale != 1)
}

// sparkplugType is the Sparkplug data type announced for a register.
func sparkplugType(reg ModbusRegister, bit bool) domain.MetricDataType {
	if bit {
		return domain.MetricDataTypeBoolean
	}
	if isScaled(reg) {
		return domain.MetricDataTypeDouble
	}
	switch strings.ToUpper(reg.DataType) {
	case "INT16":
		return domain.MetricDataTypeInt16
	case "UINT16":
		return domain.MetricDataTypeUInt16
	case "INT32":
		return domain.MetricDataTypeInt32
	case "UINT32":
		return domain.MetricDataTypeUInt32
	case "FLOAT32", "FLOAT32-IEEE":
		return domain.MetricDataTypeFloat
	case "STRING":
		return domain.MetricDataTypeString
	case "BOOL8", "BOOLEAN":
		return domain.MetricDataTypeBoolean
	default:
		return domain.ParseMetricDataType(reg.DataType)
	}
}

// orderBytes converts register bytes as read from the wire (big-endian
// registers, i.e. "AB" / "ABCD") into big-endian value bytes according to
// the configured byte order. The transformation is its own inverse, so it
// is also used when encoding writes.
func orderBytes(data []byte, byteOrder string) []byte {
	out := append([]byte(nil), data...)
	switch strings.ToUpper(byteOrder) {
	case "BA":
		for i := 0; i+1 < len(out); i += 2 {
			out[i], out[i+1] = out[i+1], out[i]
		}
	case "CDAB": // word swap
		if len(out) >= 4 {
			out[0], out[1], out[2], out[3] = data[2], data[3], data[0], data[1]
		}
	case "BADC": // byte swap inside each word
		for i := 0; i+1 < len(out); i += 2 {
			out[i], out[i+1] = out[i+1], out[i]
		}
	case "DCBA": // full reverse
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out
}

// decodeRegister converts raw register bytes to the published value.
func decodeRegister(raw []byte, reg ModbusRegister) (any, error) {
	need := int(registerWidth(reg)) * 2
	if len(raw) < need {
		return nil, fmt.Errorf("register %s: got %d bytes, need %d", reg.Name, len(raw), need)
	}
	data := orderBytes(raw[:need], reg.ByteOrder)

	var number float64
	var typed any
	switch strings.ToUpper(reg.DataType) {
	case "INT16":
		v := int16(binary.BigEndian.Uint16(data))
		number, typed = float64(v), int(v)
	case "UINT16", "FIXED", "UFIXED":
		v := binary.BigEndian.Uint16(data)
		number, typed = float64(v), uint(v)
	case "INT32":
		v := int32(binary.BigEndian.Uint32(data))
		number, typed = float64(v), int(v)
	case "UINT32":
		v := binary.BigEndian.Uint32(data)
		number, typed = float64(v), uint(v)
	case "FLOAT32", "FLOAT32-IEEE":
		v := math.Float32frombits(binary.BigEndian.Uint32(data))
		number, typed = float64(v), v
	case "STRING":
		return strings.TrimRight(string(data), "\x00 "), nil
	case "BOOL8", "BOOLEAN":
		return binary.BigEndian.Uint16(data) != 0, nil
	default:
		return nil, fmt.Errorf("register %s: unsupported data type %s", reg.Name, reg.DataType)
	}

	if isScaled(reg) {
		scale := reg.Scale
		if scale == 0 {
			scale = 1
		}
		return number * scale, nil
	}
	return typed, nil
}

// encodeRegister converts a value to register bytes for a write.
func encodeRegister(value any, reg ModbusRegister) ([]byte, error) {
	f, err := toFloat(value)
	if err != nil {
		return nil, fmt.Errorf("register %s: %w", reg.Name, err)
	}
	if isScaled(reg) {
		scale := reg.Scale
		if scale == 0 {
			scale = 1
		}
		f = f / scale
	}

	data := make([]byte, int(registerWidth(reg))*2)
	switch strings.ToUpper(reg.DataType) {
	case "INT16":
		if f < math.MinInt16 || f > math.MaxInt16 {
			return nil, fmt.Errorf("register %s: value %v out of INT16 range", reg.Name, f)
		}
		binary.BigEndian.PutUint16(data, uint16(int16(math.Round(f))))
	case "UINT16", "FIXED", "UFIXED", "BOOL8", "BOOLEAN":
		if f < 0 || f > math.MaxUint16 {
			return nil, fmt.Errorf("register %s: value %v out of UINT16 range", reg.Name, f)
		}
		binary.BigEndian.PutUint16(data, uint16(math.Round(f)))
	case "INT32":
		if f < math.MinInt32 || f > math.MaxInt32 {
			return nil, fmt.Errorf("register %s: value %v out of INT32 range", reg.Name, f)
		}
		binary.BigEndian.PutUint32(data, uint32(int32(math.Round(f))))
	case "UINT32":
		if f < 0 || f > math.MaxUint32 {
			return nil, fmt.Errorf("register %s: value %v out of UINT32 range", reg.Name, f)
		}
		binary.BigEndian.PutUint32(data, uint32(math.Round(f)))
	case "FLOAT32", "FLOAT32-IEEE":
		binary.BigEndian.PutUint32(data, math.Float32bits(float32(f)))
	default:
		return nil, fmt.Errorf("register %s: writes not supported for %s", reg.Name, reg.DataType)
	}
	return orderBytes(data, reg.ByteOrder), nil
}

func toFloat(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int8:
		return float64(x), nil
	case int16:
		return float64(x), nil
	case int32:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case uint:
		return float64(x), nil
	case uint8:
		return float64(x), nil
	case uint16:
		return float64(x), nil
	case uint32:
		return float64(x), nil
	case uint64:
		return float64(x), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	default:
		return 0, fmt.Errorf("value %v (%T) is not numeric", v, v)
	}
}

func toBool(v any) (bool, error) {
	if b, ok := v.(bool); ok {
		return b, nil
	}
	f, err := toFloat(v)
	if err != nil {
		return false, err
	}
	return f != 0, nil
}
