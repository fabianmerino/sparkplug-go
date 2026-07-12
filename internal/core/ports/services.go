package ports

import (
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
)

// MetricPayload represents a metric in the MQTT payload
type MetricPayload struct {
	Name      string `json:"name"`
	DataType  string `json:"dataType"`
	Value     any    `json:"value"`
	Timestamp int64  `json:"timestamp"`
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
