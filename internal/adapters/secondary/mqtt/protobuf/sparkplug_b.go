package protobuf

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/fabianmerino/sparkplug-host-app/internal/core/domain"
	"github.com/fabianmerino/sparkplug-host-app/internal/core/ports"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
)

var seqCounter uint64

// CreateSparkplugPayload builds a Sparkplug B payload from internal metrics
func CreateSparkplugPayload(metrics []ports.MetricPayload) (*Payload, error) {
	ts := uint64(time.Now().UnixMilli())
	seqNum := atomic.AddUint64(&seqCounter, 1)
	id := uuid.New().String()

	p := &Payload{
		Timestamp: &ts,
		Seq:       &seqNum,
		Uuid:      &id,
	}
	for _, m := range metrics {
		pm, err := convertMetricToProto(m)
		if err != nil {
			return nil, fmt.Errorf("error converting metric %s: %w", m.Name, err)
		}
		p.Metrics = append(p.Metrics, pm)
	}
	return p, nil
}

// convertMetricToProto maps internal MetricPayload to protobuf Metric
func convertMetricToProto(mp ports.MetricPayload) (*Payload_Metric, error) {
	dm, err := getProtobufDataType(mp.DataType)
	if err != nil {
		return nil, err
	}
	pm := &Payload_Metric{
		Name:      &mp.Name,
		Timestamp: proto.Uint64(uint64(time.Now().UnixMilli())),
		Datatype:  proto.Uint32(uint32(dm)),
	}
	switch dm {
	case DataType_Int8, DataType_Int16, DataType_Int32:
		val, ok := mp.Value.(int)
		if !ok {
			return nil, fmt.Errorf("value not int for %s", mp.Name)
		}
		pm.Value = &Payload_Metric_IntValue{IntValue: uint32(val)}
	case DataType_UInt8, DataType_UInt16, DataType_UInt32, DataType_UInt64:
		u64, ok := mp.Value.(uint64)
		if !ok {
			f, ok2 := mp.Value.(uint)
			if ok2 {
				u64 = uint64(f)
			}
		}
		pm.Value = &Payload_Metric_LongValue{LongValue: u64}
	case DataType_Float:
		f, ok := mp.Value.(float32)
		if !ok {
			f2, ok2 := mp.Value.(float64)
			if ok2 {
				f = float32(f2)
			}
		}
		pm.Value = &Payload_Metric_FloatValue{FloatValue: f}
	case DataType_Double:
		d, ok := mp.Value.(float64)
		if !ok {
			return nil, fmt.Errorf("value not double for %s", mp.Name)
		}
		pm.Value = &Payload_Metric_DoubleValue{DoubleValue: d}
	case DataType_Boolean:
		b, ok := mp.Value.(bool)
		if !ok {
			return nil, fmt.Errorf("value not boolean for %s", mp.Name)
		}
		pm.Value = &Payload_Metric_BooleanValue{BooleanValue: b}
	case DataType_String, DataType_Text, DataType_DateTime:
		s, ok := mp.Value.(string)
		if !ok {
			return nil, fmt.Errorf("value not string for %s", mp.Name)
		}
		pm.Value = &Payload_Metric_StringValue{StringValue: s}
	case DataType_Bytes:
		bs, ok := mp.Value.([]byte)
		if !ok {
			return nil, fmt.Errorf("value not []byte for %s", mp.Name)
		}
		pm.Value = &Payload_Metric_BytesValue{BytesValue: bs}
	}
	return pm, nil
}

// getProtobufDataType returns the generated DataType for a string
func getProtobufDataType(dt string) (DataType, error) {
	switch dt {
	case string(domain.MetricDataTypeInt8):
		return DataType_Int8, nil
	case string(domain.MetricDataTypeUInt8):
		return DataType_UInt8, nil
	case string(domain.MetricDataTypeInt16):
		return DataType_Int16, nil
	case string(domain.MetricDataTypeUInt16):
		return DataType_UInt16, nil
	case string(domain.MetricDataTypeInt32):
		return DataType_Int32, nil
	case string(domain.MetricDataTypeUInt32):
		return DataType_UInt32, nil
	case string(domain.MetricDataTypeInt64):
		return DataType_Int64, nil
	case string(domain.MetricDataTypeUInt64):
		return DataType_UInt64, nil
	case string(domain.MetricDataTypeFloat):
		return DataType_Float, nil
	case string(domain.MetricDataTypeDouble):
		return DataType_Double, nil
	case string(domain.MetricDataTypeBoolean):
		return DataType_Boolean, nil
	case string(domain.MetricDataTypeString):
		return DataType_String, nil
	case string(domain.MetricDataTypeBytes):
		return DataType_Bytes, nil
	default:
		return DataType_Unknown, fmt.Errorf("unsupported data type: %s", dt)
	}
}

// ExtractDomainMetrics converts a Sparkplug payload to domain metrics
func ExtractDomainMetrics(p *Payload, groupID, nodeID, deviceID string) ([]*domain.Metric, error) {
	if p == nil || len(p.GetMetrics()) == 0 {
		return nil, nil
	}
	result := make([]*domain.Metric, 0, len(p.GetMetrics()))
	for _, pm := range p.GetMetrics() {
		name := pm.GetName()
		if name == "" {
			continue
		}
		dt, val, err := extractMetricValue(pm)
		if err != nil {
			return nil, err
		}
		m := domain.NewMetric(groupID, nodeID, deviceID, name, dt, val)
		if ts := pm.GetTimestamp(); ts != 0 {
			m.Timestamp = time.UnixMilli(int64(ts))
		}
		result = append(result, m)
	}
	return result, nil
}

// extractMetricValue reads a protobuf metric value into domain types
func extractMetricValue(pm *Payload_Metric) (domain.MetricDataType, any, error) {
	dt := DataType(pm.GetDatatype())
	switch dt {
	case DataType_Int8, DataType_Int16, DataType_Int32:
		return domain.MetricDataTypeInt32, int(pm.GetIntValue()), nil
	case DataType_UInt8, DataType_UInt16, DataType_UInt32, DataType_UInt64:
		return domain.MetricDataTypeUInt32, uint(pm.GetLongValue()), nil
	case DataType_Float:
		return domain.MetricDataTypeFloat, pm.GetFloatValue(), nil
	case DataType_Double:
		return domain.MetricDataTypeDouble, pm.GetDoubleValue(), nil
	case DataType_Boolean:
		return domain.MetricDataTypeBoolean, pm.GetBooleanValue(), nil
	case DataType_String, DataType_Text:
		return domain.MetricDataTypeString, pm.GetStringValue(), nil
	case DataType_Bytes:
		return domain.MetricDataTypeBytes, pm.GetBytesValue(), nil
	}
	return domain.MetricDataTypeUnknown, nil, fmt.Errorf("unsupported data type: %v", dt)
}
