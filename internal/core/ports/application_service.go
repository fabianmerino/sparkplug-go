package ports

import "github.com/fabianmerino/sparkplug-host-app/internal/core/domain"

// ApplicationService define los casos de uso principales de la aplicación.
type ApplicationService interface {
	// Operaciones sobre nodos
	GetAllNodes() ([]*domain.Node, error)
	GetNodeByID(id string) (*domain.Node, error)
	SendNodeCommand(groupID, nodeID string, metrics []MetricPayload) error
	// AddNode registers a new node and requests its rebirth
	AddNode(groupID, nodeID string) (*domain.Node, error)

	// Operaciones sobre dispositivos
	GetAllDevices() ([]*domain.Device, error)
	GetDeviceByID(id string) (*domain.Device, error)
	GetDevicesByNodeID(nodeID string) ([]*domain.Device, error)
	SendDeviceCommand(groupID, nodeID, deviceID string, metrics []MetricPayload) error
	// AddDevice registers a new device and requests its rebirth
	AddDevice(groupID, nodeID, deviceID string) (*domain.Device, error)

	// Operaciones sobre métricas
	GetAllMetrics() ([]*domain.Metric, error)
	GetMetricByID(id string) (*domain.Metric, error)
	GetMetricsByDeviceID(deviceID string) ([]*domain.Metric, error)
	GetMetricsByNodeID(nodeID string) ([]*domain.Metric, error)
}
