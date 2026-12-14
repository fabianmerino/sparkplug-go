package domain

import (
	"strings"
	"time"

	"github.com/google/uuid"
)

// MetricDataType represents the type of data a metric holds
type MetricDataType string

// MetricQuality represents the quality state of a metric
type MetricQuality string

const (
	MetricDataTypeInt8     MetricDataType = "Int8"
	MetricDataTypeInt16    MetricDataType = "Int16"
	MetricDataTypeInt32    MetricDataType = "Int32"
	MetricDataTypeInt64    MetricDataType = "Int64"
	MetricDataTypeUInt8    MetricDataType = "UInt8"
	MetricDataTypeUInt16   MetricDataType = "UInt16"
	MetricDataTypeUInt32   MetricDataType = "UInt32"
	MetricDataTypeUInt64   MetricDataType = "UInt64"
	MetricDataTypeFloat    MetricDataType = "Float"
	MetricDataTypeDouble   MetricDataType = "Double"
	MetricDataTypeBoolean  MetricDataType = "Boolean"
	MetricDataTypeString   MetricDataType = "String"
	MetricDataTypeBytes    MetricDataType = "Bytes"
	MetricDataTypeDateTime MetricDataType = "DateTime"
	MetricDataTypeText     MetricDataType = "Text"
	MetricDataTypeUUID     MetricDataType = "UUID"
	MetricDataTypeUnknown  MetricDataType = "Unknown"

	// Metric Quality Constants
	MetricQualityGood  MetricQuality = "GOOD"
	MetricQualityStale MetricQuality = "STALE"
	MetricQualityBad   MetricQuality = "BAD" // Example, might need others
)

// Metric represents a Sparkplug Metric
type Metric struct {
	ID        string         `json:"id"`
	GroupID   string         `json:"group_id"`
	NodeID    string         `json:"node_id"`
	DeviceID  string         `json:"device_id"`
	Name      string         `json:"name"`
	DataType  MetricDataType `json:"data_type"`
	Value     any            `json:"value"`
	Timestamp time.Time      `json:"timestamp"`
	Quality   MetricQuality  `json:"quality"` // Added Quality field
	// Writable, Unit and Description are the metadata the last birth
	// declared for the metric (Sparkplug PropertySet).
	Writable    bool   `json:"writable"`
	Unit        string `json:"unit,omitempty"`
	Description string `json:"description,omitempty"`
}

// NewMetric creates a new Metric
func NewMetric(groupID, nodeID, deviceID, name string, dataType MetricDataType, value any) *Metric {
	return &Metric{
		ID:        uuid.New().String(),
		GroupID:   groupID,
		NodeID:    nodeID,
		DeviceID:  deviceID,
		Name:      name,
		DataType:  dataType,
		Value:     value,
		Timestamp: time.Now(),
		Quality:   MetricQualityGood, // Default quality is GOOD
	}
}

// UpdateValue updates the value and timestamp of the metric, resetting quality to GOOD
func (m *Metric) UpdateValue(value any) {
	m.Value = value
	m.Timestamp = time.Now()
	m.Quality = MetricQualityGood // Assume new value means good quality
}

// ApplySample sets a sample captured at ts. A sample older than the
// current value is ignored (it returns false), so a late or replayed
// (historical) sample never overwrites newer data. A null current value (for
// example a metric declared in a birth before its source was read) carries no
// data, so any sample replaces it even if it was captured earlier: a device
// reports its source timestamp, which can predate the birth.
func (m *Metric) ApplySample(value any, ts time.Time) bool {
	if ts.IsZero() {
		ts = time.Now()
	}
	if m.Value != nil && ts.Before(m.Timestamp) {
		return false
	}
	m.Value = value
	m.Timestamp = ts
	m.Quality = MetricQualityGood
	return true
}

// UpdateQuality updates the quality of the metric
func (m *Metric) UpdateQuality(quality MetricQuality) {
	m.Quality = quality
	// Optionally update timestamp when quality changes?
	// m.Timestamp = time.Now()
}

// ParseMetricDataType maps the data type names used across drivers, config
// files and wire formats (e.g. "INT16", "float32", "BOOL8", "Int16") to the
// canonical Sparkplug B data type. Unknown names map to MetricDataTypeUnknown.
func ParseMetricDataType(name string) MetricDataType {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "INT8", "SINT":
		return MetricDataTypeInt8
	case "INT16", "INT", "SHORT":
		return MetricDataTypeInt16
	case "INT32", "DINT", "INTEGER":
		return MetricDataTypeInt32
	case "INT64", "LINT", "LONG":
		return MetricDataTypeInt64
	case "UINT8", "BYTE", "USINT":
		return MetricDataTypeUInt8
	case "UINT16", "WORD", "UINT":
		return MetricDataTypeUInt16
	case "UINT32", "DWORD", "UDINT":
		return MetricDataTypeUInt32
	case "UINT64", "LWORD", "ULINT":
		return MetricDataTypeUInt64
	case "FLOAT", "FLOAT32", "FLOAT32-IEEE", "REAL", "FIXED", "UFIXED":
		return MetricDataTypeFloat
	case "DOUBLE", "FLOAT64", "LREAL":
		return MetricDataTypeDouble
	case "BOOLEAN", "BOOL", "BOOL8", "BIT":
		return MetricDataTypeBoolean
	case "STRING":
		return MetricDataTypeString
	case "TEXT":
		return MetricDataTypeText
	case "UUID":
		return MetricDataTypeUUID
	case "DATETIME":
		return MetricDataTypeDateTime
	case "BYTES", "BYTESTRING", "BYTEARRAY":
		return MetricDataTypeBytes
	default:
		return MetricDataTypeUnknown
	}
}

// Clone returns a copy of the metric (the value is copied shallowly; values
// are scalars or immutable).
func (m *Metric) Clone() *Metric {
	c := *m
	return &c
}
