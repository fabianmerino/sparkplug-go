package ports

import "github.com/fabianmerino/sparkplug-go/internal/core/domain"

// ApplicationService defines the main use cases of the application.
type ApplicationService interface {
	// Operations on nodes
	GetAllNodes() ([]*domain.Node, error)
	GetNodeByID(id string) (*domain.Node, error)
	SendNodeCommand(groupID, nodeID string, metrics []MetricPayload) error
	// AddNode registers a new node and requests its rebirth
	AddNode(groupID, nodeID string) (*domain.Node, error)

	// Operations on devices
	GetAllDevices() ([]*domain.Device, error)
	GetDeviceByID(id string) (*domain.Device, error)
	GetDevicesByNodeID(nodeID string) ([]*domain.Device, error)
	SendDeviceCommand(groupID, nodeID, deviceID string, metrics []MetricPayload) error
	// AddDevice registers a new device and requests its rebirth
	AddDevice(groupID, nodeID, deviceID string) (*domain.Device, error)

	// Operations on metrics
	GetAllMetrics() ([]*domain.Metric, error)
	GetMetricByID(id string) (*domain.Metric, error)
	GetMetricsByDeviceID(deviceID string) ([]*domain.Metric, error)
	GetMetricsByNodeID(nodeID string) ([]*domain.Metric, error)

	private()
}
