package domain

import (
	"time"

	"github.com/google/uuid"
)

// MetricDataType represents the type of data a metric holds
type MetricDataType string

// MetricQuality represents the quality state of a metric
type MetricQuality string

const (
	MetricDataTypeInt8    MetricDataType = "Int8"
	MetricDataTypeInt16   MetricDataType = "Int16"
	MetricDataTypeInt32   MetricDataType = "Int32"
	MetricDataTypeInt64   MetricDataType = "Int64"
	MetricDataTypeUInt8   MetricDataType = "UInt8"
	MetricDataTypeUInt16  MetricDataType = "UInt16"
	MetricDataTypeUInt32  MetricDataType = "UInt32"
	MetricDataTypeUInt64  MetricDataType = "UInt64"
	MetricDataTypeFloat   MetricDataType = "Float"
	MetricDataTypeDouble  MetricDataType = "Double"
	MetricDataTypeBoolean MetricDataType = "Boolean"
	MetricDataTypeString  MetricDataType = "String"
	MetricDataTypeBytes   MetricDataType = "Bytes"
	MetricDataTypeUnknown MetricDataType = "Unknown"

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

// UpdateQuality updates the quality of the metric
func (m *Metric) UpdateQuality(quality MetricQuality) {
	m.Quality = quality
	// Optionally update timestamp when quality changes?
	// m.Timestamp = time.Now()
}
