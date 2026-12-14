package ports

import (
	"github.com/fabianmerino/sparkplug-go/core/domain"
)

// MetricPayload represents a metric in the MQTT payload.
//
// Timestamp is the capture time in milliseconds since the Unix epoch; zero
// means "unknown" (the encoder then uses the send time for live data and
// omits it for historical data). A nil Value is encoded as a Sparkplug null
// (is_null) with the declared DataType.
type MetricPayload struct {
	Name      string `json:"name"`
	DataType  string `json:"dataType"`
	Value     any    `json:"value"`
	Timestamp int64  `json:"timestamp"`
	// Alias is the Sparkplug metric alias, when one was declared in a birth.
	Alias *uint64 `json:"alias,omitempty"`
	// IsHistorical marks a sample that was captured earlier and is being
	// replayed (e.g. store & forward); consumers must not treat it as the
	// current value.
	IsHistorical bool `json:"isHistorical,omitempty"`
	// Properties is the metric metadata announced in a birth (Sparkplug
	// PropertySet). Nil in data messages and commands.
	Properties *MetricProperties `json:"properties,omitempty"`
}

// MetricProperties is the metadata a birth declares for a metric, carried
// in the Sparkplug PropertySet under the keys "writable", "engUnit" and
// "description".
type MetricProperties struct {
	Writable    bool   `json:"writable"`
	Unit        string `json:"unit,omitempty"`
	Description string `json:"description,omitempty"`
}

// SparkplugService defines the interface for Sparkplug operations
type SparkplugService interface {
	Connect() error
	Disconnect() error
	HandleNodeBirth(groupID, nodeID string) error
	HandleNodeDeath(groupID, nodeID string) error
	HandleDeviceBirth(groupID, nodeID, deviceID string) error
	HandleDeviceDeath(groupID, nodeID, deviceID string) error
	HandleMetricUpdate(groupID, nodeID, deviceID, name string, dataType domain.MetricDataType, value any) error
	SendNodeCommand(groupID, nodeID string, metrics []MetricPayload) error
	SendDeviceCommand(groupID, nodeID, deviceID string, metrics []MetricPayload) error
	SendDeviceRebirthCommand(groupID, nodeID, deviceID string) error
	SendNodeRebirthCommand(groupID, nodeID string) error

	private()
}

// MetricsPublisher defines the interface for publishing metrics to subscribers
type MetricsPublisher interface {
	PublishNodeUpdate(node *domain.Node) error
	PublishDeviceUpdate(device *domain.Device) error
	PublishMetricUpdate(metric *domain.Metric) error
	PublishCommandResult(success bool, message string) error

	private()
}
