package ports

import (
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
)

// NodeRepository defines the interface for node storage operations
type NodeRepository interface {
	Save(node *domain.Node) error
	FindByID(id string) (*domain.Node, error)
	FindByGroupAndNodeID(groupID, nodeID string) (*domain.Node, error)
	FindAll() ([]*domain.Node, error)
	Delete(id string) error

	private()
}

// DeviceRepository defines the interface for device storage operations
type DeviceRepository interface {
	Save(device *domain.Device) error
	FindByID(id string) (*domain.Device, error)
	FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID string) (*domain.Device, error)
	FindByNodeID(nodeID string) ([]*domain.Device, error)
	FindAll() ([]*domain.Device, error)
	Delete(id string) error

	private()
}

// MetricRepository defines the interface for metric storage operations
type MetricRepository interface {
	Save(metric *domain.Metric) error
	FindByID(id string) (*domain.Metric, error)
	FindByDeviceID(deviceID string) ([]*domain.Metric, error)
	FindByNodeID(nodeID string) ([]*domain.Metric, error)
	FindByName(deviceID, name string) (*domain.Metric, error)
	FindAll() ([]*domain.Metric, error)
	Delete(id string) error

	private()
}
