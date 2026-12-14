package protobuf

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

// EncodeOptions controls the payload-level fields written by EncodePayload.
type EncodeOptions struct {
	// Seq is the Sparkplug sequence number. Nil omits the field, which is
	// what NDEATH, NCMD and DCMD payloads require.
	Seq *uint64
	// Timestamp is the payload (send) time. Zero means time.Now().
	Timestamp time.Time
}

// EncodePayload builds a Sparkplug B payload from metrics.
//
// Each metric keeps its own capture timestamp when it has one. Live metrics
// without one get the payload timestamp; historical metrics without one are
// sent without a timestamp, since the capture time is unknown.
func EncodePayload(metrics []ports.MetricPayload, opts EncodeOptions) (*Payload, error) {
	sent := opts.Timestamp
	if sent.IsZero() {
		sent = time.Now()
	}
	ts := uint64(sent.UnixMilli())
	id := uuid.NewString()

	p := &Payload{
		Timestamp: &ts,
		Uuid:      &id,
	}
	if opts.Seq != nil {
		seq := *opts.Seq % 256
		p.Seq = &seq
	}

	for _, m := range metrics {
		pm, err := EncodeMetric(m, ts)
		if err != nil {
			return nil, fmt.Errorf("error converting metric %s: %w", m.Name, err)
		}
		p.Metrics = append(p.Metrics, pm)
	}
	return p, nil
}

// CreateSparkplugPayload builds a payload without a sequence number, stamped
// with the current time. It is suitable for commands (NCMD/DCMD); Edge Node
// publications that need a seq must use EncodePayload.
func CreateSparkplugPayload(metrics []ports.MetricPayload) (*Payload, error) {
	return EncodePayload(metrics, EncodeOptions{})
}

// EncodeMetric converts a MetricPayload to its protobuf form. sentMillis is
// the payload timestamp, used for live metrics that carry no capture time.
func EncodeMetric(mp ports.MetricPayload, sentMillis uint64) (*Payload_Metric, error) {
	dt := domain.ParseMetricDataType(mp.DataType)
	pdt, err := protoDataType(dt)
	if err != nil {
		return nil, err
	}

	pm := &Payload_Metric{
		Datatype: proto.Uint32(uint32(pdt)),
	}
	if mp.Name != "" {
		pm.Name = proto.String(mp.Name)
	}
	if mp.Alias != nil {
		pm.Alias = proto.Uint64(*mp.Alias)
	}
	switch {
	case mp.Timestamp > 0:
		pm.Timestamp = proto.Uint64(uint64(mp.Timestamp))
	case !mp.IsHistorical:
		pm.Timestamp = proto.Uint64(sentMillis)
	}
	if mp.IsHistorical {
		pm.IsHistorical = proto.Bool(true)
	}
	if mp.Properties != nil {
		pm.Properties = encodeProperties(*mp.Properties)
	}

	if mp.Value == nil {
		pm.IsNull = proto.Bool(true)
		return pm, nil
	}

	switch dt {
	case domain.MetricDataTypeInt8, domain.MetricDataTypeInt16, domain.MetricDataTypeInt32:
		v, err := toInt64(mp.Value)
		if err != nil {
			return nil, err
		}
		if err := checkIntRange(dt, v); err != nil {
			return nil, err
		}
		// Two's complement in the 32-bit int_value field.
		pm.Value = &Payload_Metric_IntValue{IntValue: uint32(int32(v))}
	case domain.MetricDataTypeUInt8, domain.MetricDataTypeUInt16:
		v, err := toUint64(mp.Value)
		if err != nil {
			return nil, err
		}
		if (dt == domain.MetricDataTypeUInt8 && v > math.MaxUint8) || v > math.MaxUint16 {
			return nil, fmt.Errorf("value %d out of range for %s", v, dt)
		}
		pm.Value = &Payload_Metric_IntValue{IntValue: uint32(v)}
	case domain.MetricDataTypeUInt32, domain.MetricDataTypeUInt64:
		v, err := toUint64(mp.Value)
		if err != nil {
			return nil, err
		}
		if dt == domain.MetricDataTypeUInt32 && v > math.MaxUint32 {
			return nil, fmt.Errorf("value %d out of range for %s", v, dt)
		}
		pm.Value = &Payload_Metric_LongValue{LongValue: v}
	case domain.MetricDataTypeInt64:
		v, err := toInt64(mp.Value)
		if err != nil {
			return nil, err
		}
		pm.Value = &Payload_Metric_LongValue{LongValue: uint64(v)}
	case domain.MetricDataTypeDateTime:
		v, err := toDateTimeMillis(mp.Value)
		if err != nil {
			return nil, err
		}
		pm.Value = &Payload_Metric_LongValue{LongValue: v}
	case domain.MetricDataTypeFloat:
		v, err := toFloat64(mp.Value)
		if err != nil {
			return nil, err
		}
		pm.Value = &Payload_Metric_FloatValue{FloatValue: float32(v)}
	case domain.MetricDataTypeDouble:
		v, err := toFloat64(mp.Value)
		if err != nil {
			return nil, err
		}
		pm.Value = &Payload_Metric_DoubleValue{DoubleValue: v}
	case domain.MetricDataTypeBoolean:
		v, err := toBool(mp.Value)
		if err != nil {
			return nil, err
		}
		pm.Value = &Payload_Metric_BooleanValue{BooleanValue: v}
	case domain.MetricDataTypeString, domain.MetricDataTypeText, domain.MetricDataTypeUUID:
		pm.Value = &Payload_Metric_StringValue{StringValue: toString(mp.Value)}
	case domain.MetricDataTypeBytes:
		bs, ok := mp.Value.([]byte)
		if !ok {
			return nil, fmt.Errorf("value not []byte for %s (got %T)", mp.Name, mp.Value)
		}
		pm.Value = &Payload_Metric_BytesValue{BytesValue: bs}
	}
	return pm, nil
}

// DecodedMetric is a protobuf metric converted to Go values, with the
// Sparkplug flags that consumers need to interpret it.
type DecodedMetric struct {
	Name         string
	Alias        *uint64
	DataType     domain.MetricDataType
	Value        any
	Timestamp    int64 // capture time in ms; 0 when absent
	IsHistorical bool
	IsTransient  bool
	IsNull       bool
	// Properties holds the known PropertySet keys; nil when the metric has
	// no PropertySet (always the case outside births).
	Properties *ports.MetricProperties
}

// DecodeMetrics converts every metric in p. Metrics whose type is not
// supported (Template, DataSet, arrays...) are returned with DataType
// Unknown and a nil Value instead of failing the whole payload.
func DecodeMetrics(p *Payload) []DecodedMetric {
	if p == nil {
		return nil
	}
	out := make([]DecodedMetric, 0, len(p.GetMetrics()))
	for _, pm := range p.GetMetrics() {
		dm := DecodedMetric{
			Name:         pm.GetName(),
			Timestamp:    int64(pm.GetTimestamp()),
			IsHistorical: pm.GetIsHistorical(),
			IsTransient:  pm.GetIsTransient(),
			IsNull:       pm.GetIsNull(),
		}
		if pm.Alias != nil {
			a := pm.GetAlias()
			dm.Alias = &a
		}
		dm.Properties = decodeProperties(pm.GetProperties())
		dm.DataType, dm.Value = decodeValue(pm)
		if dm.IsNull {
			dm.Value = nil
		}
		out = append(out, dm)
	}
	return out
}

// ToMetricPayload converts a decoded metric back to the port representation.
func (d DecodedMetric) ToMetricPayload() ports.MetricPayload {
	return ports.MetricPayload{
		Name:         d.Name,
		Alias:        d.Alias,
		DataType:     string(d.DataType),
		Value:        d.Value,
		Timestamp:    d.Timestamp,
		IsHistorical: d.IsHistorical,
		Properties:   d.Properties,
	}
}

// ExtractDomainMetrics converts a Sparkplug payload to domain metrics.
// Metrics without a name (alias-only) are skipped: resolving aliases needs
// the birth context, see DecodeMetrics.
func ExtractDomainMetrics(p *Payload, groupID, nodeID, deviceID string) ([]*domain.Metric, error) {
	decoded := DecodeMetrics(p)
	if len(decoded) == 0 {
		return nil, nil
	}
	result := make([]*domain.Metric, 0, len(decoded))
	for _, dm := range decoded {
		if dm.Name == "" {
			continue
		}
		m := domain.NewMetric(groupID, nodeID, deviceID, dm.Name, dm.DataType, dm.Value)
		if dm.Timestamp != 0 {
			m.Timestamp = time.UnixMilli(dm.Timestamp)
		}
		result = append(result, m)
	}
	return result, nil
}

func decodeValue(pm *Payload_Metric) (domain.MetricDataType, any) {
	dt := DataType(pm.GetDatatype())
	switch dt {
	case DataType_Int8:
		return domain.MetricDataTypeInt8, int(int8(rawUint(pm)))
	case DataType_Int16:
		return domain.MetricDataTypeInt16, int(int16(rawUint(pm)))
	case DataType_Int32:
		return domain.MetricDataTypeInt32, int(int32(rawUint(pm)))
	case DataType_Int64:
		return domain.MetricDataTypeInt64, int64(rawUint(pm))
	case DataType_UInt8:
		return domain.MetricDataTypeUInt8, uint(uint8(rawUint(pm)))
	case DataType_UInt16:
		return domain.MetricDataTypeUInt16, uint(uint16(rawUint(pm)))
	case DataType_UInt32:
		return domain.MetricDataTypeUInt32, uint(uint32(rawUint(pm)))
	case DataType_UInt64:
		return domain.MetricDataTypeUInt64, rawUint(pm)
	case DataType_DateTime:
		return domain.MetricDataTypeDateTime, rawUint(pm)
	case DataType_Float:
		return domain.MetricDataTypeFloat, pm.GetFloatValue()
	case DataType_Double:
		return domain.MetricDataTypeDouble, pm.GetDoubleValue()
	case DataType_Boolean:
		return domain.MetricDataTypeBoolean, pm.GetBooleanValue()
	case DataType_String:
		return domain.MetricDataTypeString, pm.GetStringValue()
	case DataType_Text:
		return domain.MetricDataTypeText, pm.GetStringValue()
	case DataType_UUID:
		return domain.MetricDataTypeUUID, pm.GetStringValue()
	case DataType_Bytes:
		return domain.MetricDataTypeBytes, pm.GetBytesValue()
	default:
		return domain.MetricDataTypeUnknown, nil
	}
}

// rawUint returns the integer value regardless of which oneof field the
// sender used: implementations differ on int_value vs long_value for some
// types, so decoding is tolerant.
func rawUint(pm *Payload_Metric) uint64 {
	switch v := pm.GetValue().(type) {
	case *Payload_Metric_IntValue:
		return uint64(v.IntValue)
	case *Payload_Metric_LongValue:
		return v.LongValue
	default:
		return 0
	}
}

func protoDataType(dt domain.MetricDataType) (DataType, error) {
	switch dt {
	case domain.MetricDataTypeInt8:
		return DataType_Int8, nil
	case domain.MetricDataTypeInt16:
		return DataType_Int16, nil
	case domain.MetricDataTypeInt32:
		return DataType_Int32, nil
	case domain.MetricDataTypeInt64:
		return DataType_Int64, nil
	case domain.MetricDataTypeUInt8:
		return DataType_UInt8, nil
	case domain.MetricDataTypeUInt16:
		return DataType_UInt16, nil
	case domain.MetricDataTypeUInt32:
		return DataType_UInt32, nil
	case domain.MetricDataTypeUInt64:
		return DataType_UInt64, nil
	case domain.MetricDataTypeFloat:
		return DataType_Float, nil
	case domain.MetricDataTypeDouble:
		return DataType_Double, nil
	case domain.MetricDataTypeBoolean:
		return DataType_Boolean, nil
	case domain.MetricDataTypeString:
		return DataType_String, nil
	case domain.MetricDataTypeText:
		return DataType_Text, nil
	case domain.MetricDataTypeUUID:
		return DataType_UUID, nil
	case domain.MetricDataTypeDateTime:
		return DataType_DateTime, nil
	case domain.MetricDataTypeBytes:
		return DataType_Bytes, nil
	default:
		return DataType_Unknown, fmt.Errorf("unsupported data type: %s", dt)
	}
}

func checkIntRange(dt domain.MetricDataType, v int64) error {
	var lo, hi int64
	switch dt {
	case domain.MetricDataTypeInt8:
		lo, hi = math.MinInt8, math.MaxInt8
	case domain.MetricDataTypeInt16:
		lo, hi = math.MinInt16, math.MaxInt16
	default:
		lo, hi = math.MinInt32, math.MaxInt32
	}
	if v < lo || v > hi {
		return fmt.Errorf("value %d out of range for %s", v, dt)
	}
	return nil
}

func toInt64(v any) (int64, error) {
	switch x := v.(type) {
	case int:
		return int64(x), nil
	case int8:
		return int64(x), nil
	case int16:
		return int64(x), nil
	case int32:
		return int64(x), nil
	case int64:
		return x, nil
	case uint:
		return int64(x), nil
	case uint8:
		return int64(x), nil
	case uint16:
		return int64(x), nil
	case uint32:
		return int64(x), nil
	case uint64:
		if x > math.MaxInt64 {
			return 0, fmt.Errorf("value %d overflows int64", x)
		}
		return int64(x), nil
	case float32:
		return int64(math.Round(float64(x))), nil
	case float64:
		return int64(math.Round(x)), nil
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, nil
		}
		f, err := x.Float64()
		return int64(math.Round(f)), err
	case string:
		return strconv.ParseInt(x, 10, 64)
	default:
		return 0, fmt.Errorf("value not int-compatible (got %T)", v)
	}
}

func toUint64(v any) (uint64, error) {
	switch x := v.(type) {
	case uint:
		return uint64(x), nil
	case uint8:
		return uint64(x), nil
	case uint16:
		return uint64(x), nil
	case uint32:
		return uint64(x), nil
	case uint64:
		return x, nil
	case json.Number:
		if u, err := strconv.ParseUint(x.String(), 10, 64); err == nil {
			return u, nil
		}
	case string:
		return strconv.ParseUint(x, 10, 64)
	}
	i, err := toInt64(v)
	if err != nil {
		return 0, fmt.Errorf("value not uint-compatible (got %T)", v)
	}
	if i < 0 {
		return 0, fmt.Errorf("negative value %d for unsigned type", i)
	}
	return uint64(i), nil
}

func toFloat64(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case json.Number:
		return x.Float64()
	case string:
		return strconv.ParseFloat(x, 64)
	case uint64:
		return float64(x), nil
	}
	i, err := toInt64(v)
	if err != nil {
		return 0, fmt.Errorf("value not float-compatible (got %T)", v)
	}
	return float64(i), nil
}

func toBool(v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case string:
		return strconv.ParseBool(x)
	}
	i, err := toInt64(v)
	if err != nil {
		return false, fmt.Errorf("value not boolean (got %T)", v)
	}
	return i != 0, nil
}

func toString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	case fmt.Stringer:
		return x.String()
	default:
		return fmt.Sprint(v)
	}
}

func toDateTimeMillis(v any) (uint64, error) {
	switch x := v.(type) {
	case time.Time:
		return uint64(x.UnixMilli()), nil
	case string:
		t, err := time.Parse(time.RFC3339Nano, x)
		if err != nil {
			return 0, fmt.Errorf("invalid DateTime %q: %w", x, err)
		}
		return uint64(t.UnixMilli()), nil
	}
	return toUint64(v)
}

// Property keys of the metric PropertySet. "engUnit" follows the convention
// most Sparkplug tools use for engineering units.
const (
	PropertyWritable    = "writable"
	PropertyEngUnit     = "engUnit"
	PropertyDescription = "description"
)

func encodeProperties(p ports.MetricProperties) *Payload_PropertySet {
	ps := &Payload_PropertySet{}
	add := func(key string, dt DataType, v isPayload_PropertyValue_Value) {
		ps.Keys = append(ps.Keys, key)
		ps.Values = append(ps.Values, &Payload_PropertyValue{Type: proto.Uint32(uint32(dt)), Value: v})
	}
	add(PropertyWritable, DataType_Boolean, &Payload_PropertyValue_BooleanValue{BooleanValue: p.Writable})
	if p.Unit != "" {
		add(PropertyEngUnit, DataType_String, &Payload_PropertyValue_StringValue{StringValue: p.Unit})
	}
	if p.Description != "" {
		add(PropertyDescription, DataType_String, &Payload_PropertyValue_StringValue{StringValue: p.Description})
	}
	return ps
}

func decodeProperties(ps *Payload_PropertySet) *ports.MetricProperties {
	if ps == nil {
		return nil
	}
	var out ports.MetricProperties
	values := ps.GetValues()
	for i, key := range ps.GetKeys() {
		if i >= len(values) || values[i].GetIsNull() {
			continue
		}
		v := values[i]
		switch key {
		case PropertyWritable:
			out.Writable = v.GetBooleanValue()
		case PropertyEngUnit:
			out.Unit = v.GetStringValue()
		case PropertyDescription:
			out.Description = v.GetStringValue()
		}
	}
	return &out
}
