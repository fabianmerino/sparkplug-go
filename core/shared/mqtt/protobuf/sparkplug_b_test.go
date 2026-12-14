package protobuf

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func roundtrip(t *testing.T, metrics []ports.MetricPayload, opts EncodeOptions) (*Payload, []DecodedMetric) {
	t.Helper()
	p, err := EncodePayload(metrics, opts)
	require.NoError(t, err)
	data, err := proto.Marshal(p)
	require.NoError(t, err)
	var p2 Payload
	require.NoError(t, proto.Unmarshal(data, &p2))
	return &p2, DecodeMetrics(&p2)
}

func TestRoundtripAllScalarTypes(t *testing.T) {
	cases := []struct {
		dt   domain.MetricDataType
		in   any
		want any
	}{
		{domain.MetricDataTypeInt8, -5, -5},
		{domain.MetricDataTypeInt16, -1234, -1234},
		{domain.MetricDataTypeInt32, -100000, -100000},
		{domain.MetricDataTypeInt64, int64(-9_000_000_000), int64(-9_000_000_000)},
		{domain.MetricDataTypeUInt8, 200, uint(200)},
		{domain.MetricDataTypeUInt16, 65000, uint(65000)},
		{domain.MetricDataTypeUInt32, uint32(4_000_000_000), uint(4_000_000_000)},
		{domain.MetricDataTypeUInt64, uint64(18_000_000_000_000_000_000), uint64(18_000_000_000_000_000_000)},
		{domain.MetricDataTypeFloat, 1.5, float32(1.5)},
		{domain.MetricDataTypeDouble, 2.25, 2.25},
		{domain.MetricDataTypeBoolean, true, true},
		{domain.MetricDataTypeString, "hello", "hello"},
		{domain.MetricDataTypeText, "long text", "long text"},
		{domain.MetricDataTypeDateTime, time.UnixMilli(1700000000123), uint64(1700000000123)},
		{domain.MetricDataTypeBytes, []byte{1, 2, 3}, []byte{1, 2, 3}},
	}
	for _, tc := range cases {
		t.Run(string(tc.dt), func(t *testing.T) {
			_, decoded := roundtrip(t, []ports.MetricPayload{{Name: "m", DataType: string(tc.dt), Value: tc.in}}, EncodeOptions{})
			require.Len(t, decoded, 1)
			assert.Equal(t, tc.dt, decoded[0].DataType)
			assert.Equal(t, tc.want, decoded[0].Value)
		})
	}
}

func TestEncodeUsesSpecValueFields(t *testing.T) {
	p, err := EncodePayload([]ports.MetricPayload{
		{Name: "u16", DataType: "UInt16", Value: 7},
		{Name: "u32", DataType: "UInt32", Value: 7},
		{Name: "i64", DataType: "Int64", Value: -1},
	}, EncodeOptions{})
	require.NoError(t, err)
	assert.IsType(t, &Payload_Metric_IntValue{}, p.Metrics[0].Value)
	assert.IsType(t, &Payload_Metric_LongValue{}, p.Metrics[1].Value)
	assert.IsType(t, &Payload_Metric_LongValue{}, p.Metrics[2].Value)
	assert.Equal(t, uint64(0xFFFFFFFFFFFFFFFF), p.Metrics[2].GetLongValue())
}

func TestDecodeToleratesEitherIntegerField(t *testing.T) {
	// Some implementations send UInt32 in int_value; decode it anyway.
	p := &Payload{Metrics: []*Payload_Metric{{
		Name:     proto.String("x"),
		Datatype: proto.Uint32(uint32(DataType_UInt32)),
		Value:    &Payload_Metric_IntValue{IntValue: 42},
	}}}
	decoded := DecodeMetrics(p)
	require.Len(t, decoded, 1)
	assert.Equal(t, uint(42), decoded[0].Value)
}

func TestDataTypeAliasesAreNormalized(t *testing.T) {
	_, decoded := roundtrip(t, []ports.MetricPayload{
		{Name: "a", DataType: "INT16", Value: 3},
		{Name: "b", DataType: "float32", Value: 1.25},
		{Name: "c", DataType: "BOOL8", Value: 1},
	}, EncodeOptions{})
	assert.Equal(t, domain.MetricDataTypeInt16, decoded[0].DataType)
	assert.Equal(t, domain.MetricDataTypeFloat, decoded[1].DataType)
	assert.Equal(t, true, decoded[2].Value)
}

func TestOutOfRangeIsRejected(t *testing.T) {
	_, err := EncodePayload([]ports.MetricPayload{{Name: "x", DataType: "Int8", Value: 300}}, EncodeOptions{})
	assert.Error(t, err)
	_, err = EncodePayload([]ports.MetricPayload{{Name: "x", DataType: "UInt16", Value: -1}}, EncodeOptions{})
	assert.Error(t, err)
}

func TestNullValueKeepsDeclaredType(t *testing.T) {
	p, decoded := roundtrip(t, []ports.MetricPayload{{Name: "n", DataType: "Float", Value: nil}}, EncodeOptions{})
	assert.True(t, p.Metrics[0].GetIsNull())
	assert.Equal(t, uint32(DataType_Float), p.Metrics[0].GetDatatype())
	assert.Nil(t, p.Metrics[0].Value)
	assert.True(t, decoded[0].IsNull)
	assert.Nil(t, decoded[0].Value)
}

func TestCaptureTimestampAndHistoricalFlag(t *testing.T) {
	sent := time.UnixMilli(2_000_000)
	p, decoded := roundtrip(t, []ports.MetricPayload{
		{Name: "live-captured", DataType: "Int32", Value: 1, Timestamp: 1_000_000},
		{Name: "live-nots", DataType: "Int32", Value: 1},
		{Name: "hist", DataType: "Int32", Value: 1, Timestamp: 1_500_000, IsHistorical: true},
		{Name: "hist-legacy", DataType: "Int32", Value: 1, IsHistorical: true},
	}, EncodeOptions{Timestamp: sent})

	assert.Equal(t, uint64(2_000_000), p.GetTimestamp(), "payload carries send time")
	assert.Equal(t, int64(1_000_000), decoded[0].Timestamp, "capture time preserved")
	assert.Equal(t, int64(2_000_000), decoded[1].Timestamp, "live metric without capture time uses send time")
	assert.Equal(t, int64(1_500_000), decoded[2].Timestamp)
	assert.True(t, decoded[2].IsHistorical)
	assert.Nil(t, p.Metrics[3].Timestamp, "legacy historical entry omits timestamp")
	assert.False(t, decoded[0].IsHistorical)
}

func TestSeqIsOptionalAndWraps(t *testing.T) {
	p, _ := roundtrip(t, nil, EncodeOptions{})
	assert.Nil(t, p.Seq)

	seq := uint64(256)
	p, _ = roundtrip(t, nil, EncodeOptions{Seq: &seq})
	require.NotNil(t, p.Seq)
	assert.Equal(t, uint64(0), p.GetSeq())

	c, err := CreateSparkplugPayload(nil)
	require.NoError(t, err)
	assert.Nil(t, c.Seq, "command payloads carry no seq")
	assert.NotEmpty(t, c.GetUuid())
}

func TestAliasRoundtripAndAliasOnlyMetrics(t *testing.T) {
	alias := uint64(7)
	_, decoded := roundtrip(t, []ports.MetricPayload{{DataType: "Double", Value: 3.5, Alias: &alias}}, EncodeOptions{})
	require.Len(t, decoded, 1)
	require.NotNil(t, decoded[0].Alias)
	assert.Equal(t, uint64(7), *decoded[0].Alias)
	assert.Empty(t, decoded[0].Name)

	p, _ := EncodePayload([]ports.MetricPayload{{DataType: "Double", Value: 3.5, Alias: &alias}}, EncodeOptions{})
	dm, err := ExtractDomainMetrics(p, "g", "n", "d")
	require.NoError(t, err)
	assert.Empty(t, dm, "alias-only metrics need birth context and are skipped")
}

func TestJSONNumberValuesFromStoreAndForward(t *testing.T) {
	_, decoded := roundtrip(t, []ports.MetricPayload{
		{Name: "big", DataType: "UInt64", Value: json.Number("18000000000000000000")},
		{Name: "f", DataType: "Double", Value: json.Number("1.5")},
		{Name: "i", DataType: "Int16", Value: float64(-3)}, // plain JSON decode
	}, EncodeOptions{})
	assert.Equal(t, uint64(18_000_000_000_000_000_000), decoded[0].Value)
	assert.Equal(t, 1.5, decoded[1].Value)
	assert.Equal(t, -3, decoded[2].Value)
}

func TestUnsupportedTypeDoesNotFailPayload(t *testing.T) {
	p := &Payload{Metrics: []*Payload_Metric{
		{Name: proto.String("ds"), Datatype: proto.Uint32(uint32(DataType_DataSet))},
		{Name: proto.String("ok"), Datatype: proto.Uint32(uint32(DataType_Boolean)), Value: &Payload_Metric_BooleanValue{BooleanValue: true}},
	}}
	decoded := DecodeMetrics(p)
	require.Len(t, decoded, 2)
	assert.Equal(t, domain.MetricDataTypeUnknown, decoded[0].DataType)
	assert.Equal(t, true, decoded[1].Value)
}

func TestRoundtripMetricProperties(t *testing.T) {
	_, decoded := roundtrip(t, []ports.MetricPayload{
		{Name: "setpoint", DataType: "Int16", Value: int16(5), Properties: &ports.MetricProperties{Writable: true, Unit: "°C", Description: "Target"}},
		{Name: "temp", DataType: "Float", Value: float32(1), Properties: &ports.MetricProperties{}},
		{Name: "plain", DataType: "Float", Value: float32(1)},
	}, EncodeOptions{})
	require.Len(t, decoded, 3)
	assert.Equal(t, &ports.MetricProperties{Writable: true, Unit: "°C", Description: "Target"}, decoded[0].Properties)
	assert.Equal(t, &ports.MetricProperties{}, decoded[1].Properties, "writable=false is still announced")
	assert.Nil(t, decoded[2].Properties, "no PropertySet without properties")
	assert.Equal(t, decoded[0].Properties, decoded[0].ToMetricPayload().Properties)
}
